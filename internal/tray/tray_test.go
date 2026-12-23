package tray

import (
	"bytes"
	"encoding/binary"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"unicode/utf8"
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

func TestGenerateBadgedICO(t *testing.T) {
	unchanged, err := GenerateBadgedICO(IconBytes, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(unchanged, IconBytes) {
		t.Fatal("zero-active badge should return the original ICO unchanged")
	}

	for _, test := range []struct {
		name           string
		active, p1     int
		wantBadgeColor color.RGBA
	}{
		{name: "active", active: 3, wantBadgeColor: color.RGBA{R: 59, G: 130, B: 246, A: 255}},
		{name: "critical", active: 3, p1: 1, wantBadgeColor: color.RGBA{R: 239, G: 68, B: 68, A: 255}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := GenerateBadgedICO(IconBytes, test.active, test.p1)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) < 30 || !bytes.Equal(got[:4], []byte{0, 0, 1, 0}) {
				t.Fatalf("bad ICO header: % X", got[:min(len(got), 4)])
			}
			if binary.LittleEndian.Uint16(got[4:6]) != 1 {
				t.Fatalf("ICO image count = %d, want 1", binary.LittleEndian.Uint16(got[4:6]))
			}
			if !bytes.Equal(got[22:30], []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
				t.Fatalf("ICO frame does not contain PNG signature: % X", got[22:30])
			}
			img, err := png.Decode(bytes.NewReader(got[22:]))
			if err != nil {
				t.Fatal(err)
			}
			if img.Bounds().Dx() != 32 || img.Bounds().Dy() != 32 {
				t.Fatalf("PNG frame size = %v, want 32x32", img.Bounds())
			}
			if gotColor := color.RGBAModel.Convert(img.At(24, 24)).(color.RGBA); gotColor != test.wantBadgeColor {
				t.Errorf("badge color = %#v, want %#v", gotColor, test.wantBadgeColor)
			}
		})
	}
}

func TestFormatTooltip(t *testing.T) {
	tests := []struct {
		name string
		snap QueueSnapshot
		want string
	}{
		{name: "all clear", want: "Deck — All clear"},
		{name: "active", snap: QueueSnapshot{ActiveCount: 4}, want: "Deck — 4 active"},
		{name: "active with critical", snap: QueueSnapshot{ActiveCount: 5, CriticalCount: 2}, want: "Deck — 5 active (2 P1)"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := FormatTooltip("Deck", test.snap); got != test.want {
				t.Errorf("FormatTooltip() = %q, want %q", got, test.want)
			}
		})
	}
	long := FormatTooltip(strings.Repeat("界", 200), QueueSnapshot{ActiveCount: 1})
	if utf8.RuneCountInString(long) > 127 {
		t.Fatalf("tooltip has %d runes, want at most 127", utf8.RuneCountInString(long))
	}
	if !utf8.ValidString(long) {
		t.Fatal("tooltip truncation produced invalid UTF-8")
	}
}

func TestNewItemTracker(t *testing.T) {
	items := []QueueItem{
		{ID: "existing", Priority: "critical"},
	}
	tracker := &NewItemTracker{}
	if got := tracker.Update(items, NotifyAll); len(got) != 0 {
		t.Fatalf("initial seed returned notifications: %#v", got)
	}

	newItems := []QueueItem{
		{ID: "existing", Priority: "critical"},
		{ID: "low", Priority: "low"},
		{ID: "high", Priority: "high"},
		{ID: "critical", Priority: "critical"},
	}
	got := tracker.Update(newItems, NotifyUrgent)
	if len(got) != 2 || got[0].ID != "high" || got[1].ID != "critical" {
		t.Fatalf("urgent notifications = %#v, want high and critical only", got)
	}
	if got := tracker.Update(newItems, NotifyAll); len(got) != 0 {
		t.Fatalf("repeated IDs returned notifications: %#v", got)
	}

	allTracker := &NewItemTracker{}
	allTracker.Update(nil, NotifyAll)
	all := []QueueItem{{ID: "low", Priority: "low"}, {ID: "high", Priority: "high"}}
	if got := allTracker.Update(all, NotifyAll); len(got) != 2 {
		t.Fatalf("all-new notifications = %#v, want both items", got)
	}

	mutedTracker := &NewItemTracker{}
	mutedTracker.Update(nil, NotifyMuted)
	if got := mutedTracker.Update(all, NotifyMuted); len(got) != 0 {
		t.Fatalf("muted notifications = %#v, want none", got)
	}
	if got := mutedTracker.Update(all, NotifyAll); len(got) != 0 {
		t.Fatalf("muted IDs should still be marked seen: %#v", got)
	}
}

func TestFormatNotification(t *testing.T) {
	title, body := FormatNotification([]QueueItem{{Priority: "critical", Title: "One"}})
	if title != "TriageDeck · New CRITICAL" || body != "One" {
		t.Fatalf("single notification = (%q, %q)", title, body)
	}
	title, body = FormatNotification([]QueueItem{
		{Title: "First"},
		{Title: "Second"},
		{Title: "Third"},
	})
	if title != "TriageDeck · 3 new items" || body != "First (+2 more)" {
		t.Fatalf("multiple notification = (%q, %q)", title, body)
	}
	longItems := []QueueItem{{Priority: strings.Repeat("界", 100), Title: strings.Repeat("界", 300)}}
	title, body = FormatNotification(longItems)
	if utf8.RuneCountInString(title) > 63 || utf8.RuneCountInString(body) > 255 {
		t.Fatalf("notification lengths = (%d, %d), want at most (63, 255)",
			utf8.RuneCountInString(title), utf8.RuneCountInString(body))
	}
	if !utf8.ValidString(title) || !utf8.ValidString(body) {
		t.Fatal("notification truncation produced invalid UTF-8")
	}
}
