package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheckReleaseAndCache(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/repos/joshknutson/TriageDeck/releases/latest" {
			t.Errorf("unexpected request path %q", r.URL.Path)
		}
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("Accept = %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "TriageDeck/v1.0.0" {
			t.Errorf("User-Agent = %q", got)
		}
		_ = json.NewEncoder(w).Encode(releaseResponse{
			TagName: "v1.2.0",
			HTMLURL: "https://github.com/joshknutson/TriageDeck/releases/tag/v1.2.0",
			Name:    "Release 1.2.0",
		})
	}))
	defer server.Close()

	checker := New("v1.0.0")
	checker.APIBaseURL = server.URL
	checker.CacheTTL = time.Hour

	first, err := checker.Check(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !first.UpdateAvailable || first.LatestVersion != "v1.2.0" || first.ReleaseName != "Release 1.2.0" {
		t.Fatalf("unexpected release status: %+v", first)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests after first check = %d, want 1", got)
	}

	second, err := checker.Check(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if second.LatestVersion != first.LatestVersion || requests.Load() != 1 {
		t.Fatalf("successful result was not cached: status=%+v requests=%d", second, requests.Load())
	}
	if got := checker.Status(); got.CurrentVersion != "v1.0.0" || got.CheckedAt.IsZero() {
		t.Fatalf("Status returned incomplete snapshot: %+v", got)
	}

	if _, err := checker.Check(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests after forced check = %d, want 2", got)
	}
}

func TestCheckReleaseMetadataAndAssets(t *testing.T) {
	assetName := releaseAssetName("v1.2.0", runtime.GOOS, runtime.GOARCH)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name":     "v1.2.0",
			"html_url":     "https://github.com/example/triagedeck/releases/tag/v1.2.0",
			"name":         "Release 1.2.0",
			"body":         "## Changes\n\n- New feature",
			"published_at": "2026-01-02T03:04:05Z",
			"assets": []map[string]string{
				{"name": assetName, "browser_download_url": "https://example.test/" + assetName},
				{"name": "checksums.txt", "browser_download_url": "https://example.test/checksums.txt"},
				{"name": "triagedeck_1.2.0_other_arch.tar.gz", "browser_download_url": "https://example.test/other"},
			},
		})
	}))
	defer server.Close()

	checker := New("1.0.0")
	checker.APIBaseURL = server.URL
	status, err := checker.Check(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if status.ReleaseNotes != "## Changes\n\n- New feature" || status.PublishedAt != "2026-01-02T03:04:05Z" {
		t.Fatalf("release metadata = %+v", status)
	}
	if status.AssetName != assetName || status.AssetURL != "https://example.test/"+assetName ||
		status.ChecksumURL != "https://example.test/checksums.txt" {
		t.Fatalf("release assets = %+v", status)
	}
	if !status.UpdateAvailable || !status.CanSelfUpdate {
		t.Fatalf("expected self-updatable release, got %+v", status)
	}

	checker.CurrentVersion = "dev"
	status, err = checker.Check(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if status.CanSelfUpdate {
		t.Fatalf("development build should not self-update: %+v", status)
	}
}

func TestApplyToDirReplacesExecutableAndKeepsOld(t *testing.T) {
	runApplyTest(t, false)
}

func TestApplyToDirRejectsChecksumMismatchWithoutReplacingExecutable(t *testing.T) {
	runApplyTest(t, true)
}

func TestCleanupOldBinaries(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "triagedeck")
	for _, name := range []string{"triagedeck.old", "triagedeck-tray.exe.old", "triagedeck"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	CleanupOldBinaries(executable)
	for _, name := range []string{"triagedeck.old", "triagedeck-tray.exe.old"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("backup %q remains after cleanup: %v", name, err)
		}
	}
	if _, err := os.Stat(executable); err != nil {
		t.Fatalf("current executable was removed: %v", err)
	}
}

func TestExtractExecutablesRejectsPathTraversal(t *testing.T) {
	dir := t.TempDir()
	stage := filepath.Join(dir, "stage")
	if err := os.Mkdir(stage, 0o700); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(dir, "release")
	name := "../triagedeck"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(archivePath, makeTraversalArchive(t, name), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := extractExecutables(archivePath, stage, map[string]bool{filepath.Base(name): true}); err == nil {
		t.Fatal("extractExecutables accepted a path traversal entry")
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.Base(name))); !os.IsNotExist(err) {
		t.Fatalf("path traversal wrote outside staging directory: %v", err)
	}
}

func runApplyTest(t *testing.T, mismatch bool) {
	t.Helper()
	executableName := "triagedeck"
	if runtime.GOOS == "windows" {
		executableName += ".exe"
	}
	assetName := releaseAssetName("v1.2.0", runtime.GOOS, runtime.GOARCH)
	newBinary := []byte("updated executable bytes")
	archive := makeUpdateArchive(t, executableName, newBinary)
	sum := sha256.Sum256(archive)
	checksum := fmt.Sprintf("%x  %s\n", sum, assetName)
	if mismatch {
		checksum = strings.Repeat("0", 64) + "  " + assetName + "\n"
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/example/triagedeck/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.2.0",
				"assets": []map[string]string{
					{"name": assetName, "browser_download_url": serverURL(r) + "/archive"},
					{"name": "checksums.txt", "browser_download_url": serverURL(r) + "/checksums"},
				},
			})
		case "/archive":
			_, _ = w.Write(archive)
		case "/checksums":
			_, _ = io.WriteString(w, checksum)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	dir := t.TempDir()
	executable := filepath.Join(dir, executableName)
	if err := os.WriteFile(executable, []byte("original executable"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executable+".old", []byte("stale backup"), 0o600); err != nil {
		t.Fatal(err)
	}

	checker := New("1.0.0")
	checker.Repo = "example/triagedeck"
	checker.APIBaseURL = server.URL
	checker.HTTPClient = server.Client()
	result, err := checker.ApplyToDir(context.Background(), executable)
	if mismatch {
		if err == nil || !strings.Contains(err.Error(), "SHA-256 checksum mismatch") {
			t.Fatalf("ApplyToDir error = %v, want checksum mismatch", err)
		}
		got, readErr := os.ReadFile(executable)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if string(got) != "original executable" {
			t.Fatalf("original executable changed after checksum failure: %q", got)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, newBinary) {
		t.Fatalf("updated executable = %q, want %q", got, newBinary)
	}
	old, err := os.ReadFile(executable + ".old")
	if err != nil {
		t.Fatal(err)
	}
	if string(old) != "original executable" {
		t.Fatalf("backup executable = %q", old)
	}
	if result.UpdatedVersion != "v1.2.0" || result.PreviousVersion != "1.0.0" ||
		result.ExecutablePath != executable || len(result.UpdatedFiles) != 1 {
		t.Fatalf("apply result = %+v", result)
	}
}

func serverURL(r *http.Request) string {
	return "http://" + r.Host
}

func makeUpdateArchive(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if runtime.GOOS == "windows" {
		writer := zip.NewWriter(&buffer)
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(content); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		return buffer.Bytes()
	}
	gz := gzip.NewWriter(&buffer)
	writer := tar.NewWriter(gz)
	if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestCheckFallsBackToHighestTagOnNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/joshknutson/TriageDeck/releases/latest":
			http.NotFound(w, r)
		case "/repos/joshknutson/TriageDeck/tags":
			if got := r.URL.Query().Get("per_page"); got != "10" {
				t.Errorf("per_page = %q, want 10", got)
			}
			_ = json.NewEncoder(w).Encode([]tagResponse{
				{Name: "v0.9.9"},
				{Name: "v1.0.0-rc.1"},
				{Name: "v1.0.0"},
				{Name: "not-a-version"},
			})
		default:
			t.Errorf("unexpected request path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	checker := New("0.9.0")
	checker.APIBaseURL = server.URL
	status, err := checker.Check(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if status.LatestVersion != "v1.0.0" || !status.UpdateAvailable {
		t.Fatalf("unexpected fallback status: %+v", status)
	}
	if status.ReleaseURL != "https://github.com/joshknutson/TriageDeck/releases/tag/v1.0.0" {
		t.Fatalf("fallback release URL = %q", status.ReleaseURL)
	}
	if status.AssetName != releaseAssetName("v1.0.0", runtime.GOOS, runtime.GOARCH) {
		t.Fatalf("fallback asset name = %q", status.AssetName)
	}
}

func TestCheckReportsHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	checker := New("dev")
	checker.APIBaseURL = server.URL
	status, err := checker.Check(context.Background(), false)
	if err == nil || status.Error == "" || status.CurrentVersion != "dev" {
		t.Fatalf("expected explicit error status, got status=%+v err=%v", status, err)
	}
	if got := checker.Status(); got.Error == "" || got.CurrentVersion != "dev" {
		t.Fatalf("Status lost error or current version: %+v", got)
	}
}

func makeTraversalArchive(t *testing.T, name string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if runtime.GOOS == "windows" {
		writer := zip.NewWriter(&buffer)
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte("malicious")); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		return buffer.Bytes()
	}
	gz := gzip.NewWriter(&buffer)
	writer := tar.NewWriter(gz)
	if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: 9, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(writer, "malicious"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestIsNewer(t *testing.T) {
	tests := []struct {
		current string
		latest  string
		want    bool
	}{
		{"0.1.0", "0.1.1", true},
		{"v1.9.9", "v2.0.0", true},
		{"1.2.3-rc.1", "v1.2.4", true},
		{"1.2.3", "1.2.3-beta.1", false},
		{"dev", "1.0.0", false},
		{"1.2", "1.2.3", false},
		{"1.2.3", "1.2.3.4", false},
	}
	for _, test := range tests {
		t.Run(test.current+"-"+test.latest, func(t *testing.T) {
			if got := IsNewer(test.current, test.latest); got != test.want {
				t.Errorf("IsNewer(%q, %q) = %t, want %t", test.current, test.latest, got, test.want)
			}
		})
	}
}
