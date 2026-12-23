package tray

import (
	"strings"
	"testing"
)

func TestIconBytes(t *testing.T) {
	if len(IconBytes) == 0 {
		t.Fatal("IconBytes is empty")
	}
	want := []byte{0x00, 0x00, 0x01, 0x00}
	if len(IconBytes) < len(want) {
		t.Fatalf("IconBytes too short: %d", len(IconBytes))
	}
	if string(IconBytes[:4]) != string(want) {
		t.Fatalf("IconBytes magic = % X, want % X", IconBytes[:4], want)
	}
}

func TestDefaultDataDir(t *testing.T) {
	if !strings.HasSuffix(DefaultDataDir(), "TriageDeck") {
		t.Fatalf("DefaultDataDir() = %q, want suffix TriageDeck", DefaultDataDir())
	}
}
