package clidetect

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

type DetectedCLIs struct {
	Az       bool `json:"az"`
	SF       bool `json:"sf"`
	GH       bool `json:"gh"`
	Claude   bool `json:"claude"`
	Copilot  bool `json:"copilot"`
	AGY      bool `json:"agy"`
	OpenCode bool `json:"opencode"`
	Gemini   bool `json:"gemini"`
}

func (d DetectedCLIs) DetectedAIProviders() []string {
	providers := make([]string, 0, 5)
	for _, entry := range []struct {
		ok   bool
		name string
	}{{d.Claude, "claude"}, {d.Copilot, "copilot"}, {d.OpenCode, "opencode"}, {d.AGY, "agy"}, {d.Gemini, "gemini"}} {
		if entry.ok {
			providers = append(providers, entry.name)
		}
	}
	return providers
}

type LookPathFunc func(string) (string, error)

var cache struct {
	sync.Mutex
	value     DetectedCLIs
	expiresAt time.Time
}

func Detect() DetectedCLIs { return detectCached(time.Now(), Resolve) }

func detectCached(now time.Time, lookPath LookPathFunc) DetectedCLIs {
	cache.Lock()
	defer cache.Unlock()
	if now.Before(cache.expiresAt) {
		return cache.value
	}
	cache.value = DetectUncachedWith(lookPath)
	cache.expiresAt = now.Add(60 * time.Second)
	return cache.value
}

func DetectUncached() DetectedCLIs { return DetectUncachedWith(Resolve) }

func DetectUncachedWith(lookPath LookPathFunc) DetectedCLIs {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	_, azErr := lookPath("az")
	_, sfErr := lookPath("sf")
	_, ghErr := lookPath("gh")
	_, claudeErr := lookPath("claude")
	_, copilotErr := lookPath("copilot")
	_, agyErr := lookPath("agy")
	_, opencodeErr := lookPath("opencode")
	_, geminiErr := lookPath("gemini")
	return DetectedCLIs{Az: azErr == nil, SF: sfErr == nil, GH: ghErr == nil, Claude: claudeErr == nil, Copilot: copilotErr == nil, AGY: agyErr == nil, OpenCode: opencodeErr == nil, Gemini: geminiErr == nil}
}

// Resolve locates an executable on PATH, falling back to common per-user and
// system install directories (useful when launched from a GUI tray with a stale PATH).
func Resolve(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}
	return resolveInDirs(name, fallbackDirs())
}

func resolveInDirs(name string, dirs []string) (string, error) {
	exts := []string{""}
	if runtime.GOOS == "windows" {
		exts = []string{".exe", ".cmd", ".bat", ""}
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		for _, ext := range exts {
			candidate := filepath.Join(dir, name+ext)
			info, err := os.Stat(candidate)
			if err == nil && !info.IsDir() {
				return candidate, nil
			}
		}
	}
	return "", errors.New("executable file not found in PATH or common install directories")
}

func fallbackDirs() []string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "windows" {
		localAppData := os.Getenv("LOCALAPPDATA")
		appData := os.Getenv("APPDATA")
		programFiles := os.Getenv("ProgramFiles")
		programFilesX86 := os.Getenv("ProgramFiles(x86)")
		return []string{
			filepath.Join(home, ".local", "bin"),
			filepath.Join(localAppData, "agy", "bin"),
			filepath.Join(localAppData, "GitHubCopilotCLI"),
			filepath.Join(localAppData, "Programs", "claude"),
			filepath.Join(localAppData, "Programs", "Microsoft VS Code", "bin", "copilot-shim"),
			filepath.Join(programFiles, "Microsoft VS Code", "bin", "copilot-shim"),
			filepath.Join(appData, "npm"),
			filepath.Join(programFiles, "GitHub CLI"),
			filepath.Join(programFiles, "sf", "bin"),
			filepath.Join(programFiles, "Microsoft SDKs", "Azure", "CLI2", "wbin"),
			filepath.Join(programFilesX86, "Microsoft SDKs", "Azure", "CLI2", "wbin"),
		}
	}
	return []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".npm-global", "bin"),
		"/opt/homebrew/bin",
		"/usr/local/bin",
	}
}
