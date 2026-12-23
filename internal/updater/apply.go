package updater

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var (
	ErrNoUpdateAvailable     = errors.New("no update is available")
	ErrSelfUpdateUnsupported = errors.New("self-update is not supported for this release")
)

const (
	applyTimeout    = 2 * time.Minute
	maxArchiveBytes = 512 << 20
	maxFileBytes    = 256 << 20
)

// ApplyResult describes a successfully downloaded and installed release.
type ApplyResult struct {
	UpdatedVersion   string   `json:"updated_version"`
	PreviousVersion  string   `json:"previous_version"`
	ExecutablePath   string   `json:"executable_path"`
	UpdatedFiles     []string `json:"updated_files"`
	RestartScheduled bool     `json:"restart_scheduled"`
}

// Apply checks GitHub again and replaces the currently running executable.
func (c *Checker) Apply(ctx context.Context) (ApplyResult, error) {
	exe, err := os.Executable()
	if err != nil {
		return ApplyResult{}, fmt.Errorf("locate current executable: %w", err)
	}
	return c.ApplyToDir(ctx, exe)
}

// CleanupOldBinaries best-effort removes TriageDeck backups left beside an executable by an earlier update.
func CleanupOldBinaries(exePath string) {
	if exePath == "" {
		return
	}
	dir := filepath.Dir(exePath)
	candidates := map[string]struct{}{
		filepath.Join(dir, filepath.Base(exePath)+".old"): {},
	}
	if matches, err := filepath.Glob(filepath.Join(dir, "triagedeck*.old")); err == nil {
		for _, match := range matches {
			candidates[match] = struct{}{}
		}
	}
	for file := range candidates {
		_ = os.Remove(file)
	}
}

// ApplyToDir checks GitHub again, verifies the release archive, and replaces currentExe.
func (c *Checker) ApplyToDir(ctx context.Context, currentExe string) (ApplyResult, error) {
	applyCtx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()

	status, err := c.Check(applyCtx, true)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("check latest release: %w", err)
	}
	if !status.UpdateAvailable {
		return ApplyResult{}, ErrNoUpdateAvailable
	}
	if !status.CanSelfUpdate || status.AssetURL == "" {
		return ApplyResult{}, ErrSelfUpdateUnsupported
	}

	currentExe, err = filepath.Abs(currentExe)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("resolve executable path: %w", err)
	}
	info, err := os.Stat(currentExe)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("stat current executable: %w", err)
	}
	if !info.Mode().IsRegular() {
		return ApplyResult{}, fmt.Errorf("current executable %q is not a regular file", currentExe)
	}

	tmpDir, err := os.MkdirTemp("", "triagedeck-update-*")
	if err != nil {
		return ApplyResult{}, fmt.Errorf("create update temp directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	archivePath := filepath.Join(tmpDir, status.AssetName)
	if err := downloadToFile(applyCtx, c.httpClient(), status.AssetURL, archivePath, maxArchiveBytes); err != nil {
		return ApplyResult{}, fmt.Errorf("download update archive: %w", err)
	}
	if status.ChecksumURL != "" {
		checksums, err := downloadBytes(applyCtx, c.httpClient(), status.ChecksumURL, 1<<20)
		if err != nil {
			return ApplyResult{}, fmt.Errorf("download release checksums: %w", err)
		}
		if err := verifyChecksum(archivePath, status.AssetName, checksums); err != nil {
			return ApplyResult{}, err
		}
	}

	executableNames := map[string]bool{filepath.Base(currentExe): true}
	if runtime.GOOS == "windows" {
		for _, name := range []string{"triagedeck.exe", "triagedeck-tray.exe"} {
			if name != filepath.Base(currentExe) {
				if siblingInfo, err := os.Stat(filepath.Join(filepath.Dir(currentExe), name)); err == nil && siblingInfo.Mode().IsRegular() {
					executableNames[name] = true
				}
			}
		}
	}
	extracted, err := extractExecutables(archivePath, tmpDir, executableNames)
	if err != nil {
		return ApplyResult{}, err
	}
	if extracted[filepath.Base(currentExe)] == "" {
		return ApplyResult{}, fmt.Errorf("release archive does not contain executable %q", filepath.Base(currentExe))
	}

	targets := []string{currentExe}
	if runtime.GOOS == "windows" {
		for name := range executableNames {
			if name != filepath.Base(currentExe) && extracted[name] != "" {
				targets = append(targets, filepath.Join(filepath.Dir(currentExe), name))
			}
		}
	}
	updatedFiles, err := replaceExecutables(targets, extracted)
	if err != nil {
		return ApplyResult{}, err
	}
	return ApplyResult{
		UpdatedVersion:  status.LatestVersion,
		PreviousVersion: c.CurrentVersion,
		ExecutablePath:  currentExe,
		UpdatedFiles:    updatedFiles,
	}, nil
}

func (c *Checker) httpClient() *http.Client {
	if c.HTTPClient == nil {
		return &http.Client{Timeout: applyTimeout}
	}
	client := *c.HTTPClient
	client.Timeout = applyTimeout
	return &client
}

func downloadToFile(ctx context.Context, client *http.Client, source, destination string, maxBytes int64) error {
	resp, err := getURL(ctx, client, source)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create archive file: %w", err)
	}
	written, copyErr := io.Copy(file, io.LimitReader(resp.Body, maxBytes+1))
	closeErr := file.Close()
	if copyErr != nil {
		return fmt.Errorf("write archive file: %w", copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close archive file: %w", closeErr)
	}
	if written > maxBytes {
		return fmt.Errorf("download exceeds the %d-byte size limit", maxBytes)
	}
	return nil
}

func downloadBytes(ctx context.Context, client *http.Client, source string, maxBytes int64) ([]byte, error) {
	resp, err := getURL(ctx, client, source)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read download: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("download exceeds the %d-byte size limit", maxBytes)
	}
	return data, nil
}

func getURL(ctx context.Context, client *http.Client, source string) (*http.Response, error) {
	parsed, err := url.Parse(source)
	if err != nil || parsed.Host == "" || parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("invalid download URL %q", source)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, fmt.Errorf("create download request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request download: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("download returned HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

func verifyChecksum(archivePath, assetName string, checksums []byte) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open downloaded archive for checksum: %w", err)
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		file.Close()
		return fmt.Errorf("calculate downloaded archive checksum: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close downloaded archive: %w", err)
	}
	expected := ""
	scanner := bufio.NewScanner(strings.NewReader(string(checksums)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && strings.TrimLeft(fields[len(fields)-1], "*") == assetName {
			expected = fields[0]
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read checksums.txt: %w", err)
	}
	if expected == "" {
		return fmt.Errorf("checksums.txt has no SHA-256 entry for %s", assetName)
	}
	if decoded, err := hex.DecodeString(expected); err != nil || len(decoded) != sha256.Size {
		return fmt.Errorf("checksums.txt has an invalid SHA-256 entry for %s", assetName)
	}
	actual := hex.EncodeToString(hash.Sum(nil))
	if !strings.EqualFold(expected, actual) {
		return fmt.Errorf("SHA-256 checksum mismatch for %s: expected %s, got %s", assetName, expected, actual)
	}
	return nil
}

func extractExecutables(archivePath, destination string, allowed map[string]bool) (map[string]string, error) {
	if runtime.GOOS == "windows" {
		return extractZip(archivePath, destination, allowed)
	}
	return extractTarGz(archivePath, destination, allowed)
}

func extractZip(archivePath, destination string, allowed map[string]bool) (map[string]string, error) {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return nil, fmt.Errorf("open update zip: %w", err)
	}
	defer reader.Close()
	extracted := make(map[string]string)
	for _, file := range reader.File {
		if err := validateArchivePath(file.Name); err != nil {
			return nil, err
		}
		name := path.Base(file.Name)
		if !allowed[name] || file.FileInfo().IsDir() {
			continue
		}
		if file.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("release archive executable %q is a symbolic link", name)
		}
		if extracted[name] != "" {
			return nil, fmt.Errorf("release archive contains duplicate executable %q", name)
		}
		source, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("open executable %q in archive: %w", name, err)
		}
		target, copyErr := writeExtracted(destination, name, source, int64(file.UncompressedSize64))
		closeErr := source.Close()
		if copyErr != nil {
			return nil, copyErr
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close executable %q in archive: %w", name, closeErr)
		}
		extracted[name] = target
	}
	return extracted, nil
}

func extractTarGz(archivePath, destination string, allowed map[string]bool) (map[string]string, error) {
	file, err := os.Open(archivePath)
	if err != nil {
		return nil, fmt.Errorf("open update archive: %w", err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return nil, fmt.Errorf("open update tar.gz: %w", err)
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	extracted := make(map[string]string)
	var totalSize int64
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read update tar.gz: %w", err)
		}
		if header.Size < 0 || header.Size > maxArchiveBytes-totalSize {
			return nil, fmt.Errorf("release tar.gz exceeds the expanded size limit")
		}
		totalSize += header.Size
		if err := validateArchivePath(header.Name); err != nil {
			return nil, err
		}
		name := path.Base(header.Name)
		if !allowed[name] || header.Typeflag == tar.TypeDir {
			continue
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			return nil, fmt.Errorf("release archive executable %q is not a regular file", name)
		}
		if extracted[name] != "" {
			return nil, fmt.Errorf("release archive contains duplicate executable %q", name)
		}
		target, err := writeExtracted(destination, name, reader, header.Size)
		if err != nil {
			return nil, err
		}
		extracted[name] = target
	}
	return extracted, nil
}

func validateArchivePath(name string) error {
	if name == "" || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") {
		return fmt.Errorf("release archive contains unsafe path %q", name)
	}
	for _, component := range strings.Split(name, "/") {
		if component == ".." {
			return fmt.Errorf("release archive contains unsafe path %q", name)
		}
	}
	if len(name) >= 2 && name[1] == ':' {
		return fmt.Errorf("release archive contains unsafe path %q", name)
	}
	return nil
}

func writeExtracted(destination, name string, source io.Reader, declaredSize int64) (string, error) {
	if declaredSize < 0 || declaredSize > maxFileBytes {
		return "", fmt.Errorf("release archive executable %q exceeds the size limit", name)
	}
	target := filepath.Join(destination, name)
	file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return "", fmt.Errorf("create extracted executable %q: %w", name, err)
	}
	written, copyErr := io.Copy(file, io.LimitReader(source, maxFileBytes+1))
	closeErr := file.Close()
	if copyErr != nil {
		return "", fmt.Errorf("extract executable %q: %w", name, copyErr)
	}
	if closeErr != nil {
		return "", fmt.Errorf("close extracted executable %q: %w", name, closeErr)
	}
	if written > maxFileBytes || declaredSize > 0 && written != declaredSize {
		return "", fmt.Errorf("release archive executable %q has an invalid size", name)
	}
	if err := os.Chmod(target, 0o755); err != nil {
		return "", fmt.Errorf("set executable permissions for %q: %w", name, err)
	}
	return target, nil
}

func replaceExecutables(targets []string, extracted map[string]string) ([]string, error) {
	updated := make([]string, 0, len(targets))
	backups := make(map[string]string, len(targets))
	rollback := func() {
		for i := len(updated) - 1; i >= 0; i-- {
			target := updated[i]
			_ = os.Remove(target)
			if backup := backups[target]; backup != "" {
				_ = os.Rename(backup, target)
			}
		}
	}
	for _, target := range targets {
		name := filepath.Base(target)
		source := extracted[name]
		if source == "" {
			continue
		}
		temp, err := os.CreateTemp(filepath.Dir(target), "."+name+"-update-*")
		if err != nil {
			rollback()
			return nil, fmt.Errorf("stage updated executable %q: %w", target, err)
		}
		sourceFile, err := os.Open(source)
		if err != nil {
			_ = temp.Close()
			_ = os.Remove(temp.Name())
			rollback()
			return nil, fmt.Errorf("open extracted executable %q: %w", name, err)
		}
		_, copyErr := io.Copy(temp, sourceFile)
		sourceCloseErr := sourceFile.Close()
		if copyErr != nil || sourceCloseErr != nil {
			_ = temp.Close()
			_ = os.Remove(temp.Name())
			rollback()
			if copyErr != nil {
				return nil, fmt.Errorf("write updated executable %q: %w", target, copyErr)
			}
			return nil, fmt.Errorf("close extracted executable %q: %w", name, sourceCloseErr)
		}
		if err := temp.Chmod(0o755); err != nil {
			_ = temp.Close()
			_ = os.Remove(temp.Name())
			rollback()
			return nil, fmt.Errorf("set executable permissions for %q: %w", target, err)
		}
		if err := temp.Close(); err != nil {
			_ = os.Remove(temp.Name())
			rollback()
			return nil, fmt.Errorf("close staged executable %q: %w", target, err)
		}
		backup := target + ".old"
		_ = os.Remove(backup)
		if err := os.Rename(target, backup); err != nil {
			_ = os.Remove(temp.Name())
			rollback()
			return nil, fmt.Errorf("back up current executable %q: %w", target, err)
		}
		backups[target] = backup
		if err := os.Rename(temp.Name(), target); err != nil {
			_ = os.Rename(backup, target)
			_ = os.Remove(temp.Name())
			rollback()
			return nil, fmt.Errorf("install updated executable %q: %w", target, err)
		}
		updated = append(updated, target)
	}
	return updated, nil
}
