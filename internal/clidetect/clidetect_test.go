package clidetect

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func TestDetectUncachedWith(t *testing.T) {
	var names []string
	got := DetectUncachedWith(func(name string) (string, error) {
		names = append(names, name)
		switch name {
		case "az", "gh", "claude", "opencode":
			return "C:\\tools\\" + name + ".exe", nil
		default:
			return "", errors.New("not found")
		}
	})
	if !reflect.DeepEqual(names, []string{"az", "sf", "gh", "claude", "copilot", "agy", "opencode", "gemini"}) {
		t.Fatalf("lookups = %#v", names)
	}
	want := DetectedCLIs{Az: true, GH: true, Claude: true, OpenCode: true}
	if got != want {
		t.Fatalf("detected = %+v, want %+v", got, want)
	}
}

func TestDetectedAIProviders(t *testing.T) {
	got := (DetectedCLIs{Gemini: true, AGY: true, Copilot: true, OpenCode: true, Claude: true}).DetectedAIProviders()
	want := []string{"claude", "copilot", "opencode", "agy", "gemini"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DetectedAIProviders() = %#v, want %#v", got, want)
	}
}

func TestDetectCachesForSixtySeconds(t *testing.T) {
	cache.Lock()
	oldValue, oldExpires := cache.value, cache.expiresAt
	cache.value = DetectedCLIs{}
	cache.expiresAt = time.Time{}
	cache.Unlock()
	t.Cleanup(func() {
		cache.Lock()
		cache.value, cache.expiresAt = oldValue, oldExpires
		cache.Unlock()
	})
	calls := 0
	lookPath := func(name string) (string, error) {
		calls++
		return name, nil
	}
	now := time.Now()
	first := detectCached(now, lookPath)
	second := detectCached(now.Add(59*time.Second), lookPath)
	want := DetectedCLIs{Az: true, SF: true, GH: true, Claude: true, Copilot: true, AGY: true, OpenCode: true, Gemini: true}
	if first != want || first != second || calls != 8 {
		t.Fatalf("first=%+v second=%+v lookups=%d", first, second, calls)
	}
	third := detectCached(now.Add(61*time.Second), lookPath)
	if third != first || calls != 16 {
		t.Fatalf("expired detection=%+v lookups=%d", third, calls)
	}
}

func TestResolveInDirs(t *testing.T) {
	dir := t.TempDir()
	name := "agy"
	filename := name
	if runtime.GOOS == "windows" {
		filename = name + ".exe"
	}
	want := filepath.Join(dir, filename)
	if err := os.WriteFile(want, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	got, err := resolveInDirs(name, []string{filepath.Join(dir, "missing"), dir})
	if err != nil {
		t.Fatalf("resolveInDirs error: %v", err)
	}
	if got != want {
		t.Fatalf("resolveInDirs = %q, want %q", got, want)
	}
	if _, err := resolveInDirs("nonexistent-cli", []string{dir}); err == nil {
		t.Fatal("expected error for missing binary")
	}
}