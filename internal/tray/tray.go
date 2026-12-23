package tray

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type NotifyMode string

const (
	NotifyUrgent NotifyMode = "urgent"
	NotifyAll    NotifyMode = "all"
	NotifyMuted  NotifyMode = "muted"
)

type QueueItem struct {
	ID       string
	PluginID string
	Title    string
	Priority string
}

type QueueSnapshot struct {
	ActiveCount   int
	CriticalCount int
	Items         []QueueItem
}

type UpdateStatus struct {
	Label      string
	ReleaseURL string
	Available  bool
}

type Options struct {
	Title          string
	Tooltip        string
	AppURL         string
	SetupURL       string
	OnSyncNow      func()
	OnCheckUpdates func(force bool) UpdateStatus
	OnQuit         func()
	OnPollQueue    func(ctx context.Context) QueueSnapshot
	PollInterval   time.Duration
}

type NewItemTracker struct {
	mu       sync.Mutex
	knownIDs map[string]struct{}
	seeded   bool
}

// Update remembers all current IDs and returns new items accepted by mode.
func (t *NewItemTracker) Update(items []QueueItem, mode NotifyMode) []QueueItem {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.knownIDs == nil {
		t.knownIDs = make(map[string]struct{})
	}
	if !t.seeded {
		for _, item := range items {
			t.knownIDs[item.ID] = struct{}{}
		}
		t.seeded = true
		return nil
	}

	var newItems []QueueItem
	for _, item := range items {
		if _, ok := t.knownIDs[item.ID]; ok {
			continue
		}
		t.knownIDs[item.ID] = struct{}{}
		if shouldNotify(mode, item.Priority) {
			newItems = append(newItems, item)
		}
	}
	return newItems
}

func shouldNotify(mode NotifyMode, priority string) bool {
	switch mode {
	case NotifyAll:
		return true
	case NotifyMuted:
		return false
	case "", NotifyUrgent:
		return strings.EqualFold(priority, "critical") || strings.EqualFold(priority, "high")
	default:
		return false
	}
}

func FormatTooltip(baseTitle string, snap QueueSnapshot) string {
	var tooltip string
	switch {
	case snap.ActiveCount <= 0:
		tooltip = baseTitle + " — All clear"
	case snap.CriticalCount > 0:
		tooltip = fmt.Sprintf("%s — %d active (%d P1)", baseTitle, snap.ActiveCount, snap.CriticalCount)
	default:
		tooltip = fmt.Sprintf("%s — %d active", baseTitle, snap.ActiveCount)
	}
	return truncateRunes(tooltip, 127)
}

func FormatNotification(newItems []QueueItem) (title, body string) {
	switch len(newItems) {
	case 0:
		return "", ""
	case 1:
		title = "TriageDeck · New " + strings.ToUpper(newItems[0].Priority)
		body = newItems[0].Title
	default:
		title = fmt.Sprintf("TriageDeck · %d new items", len(newItems))
		body = newItems[0].Title + fmt.Sprintf(" (+%d more)", len(newItems)-1)
	}
	return truncateRunes(title, 63), truncateRunes(body, 255)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

// DefaultDataDir returns TriageDeck's per-user configuration directory.
func DefaultDataDir() string {
	configDir, err := os.UserConfigDir()
	if err != nil || configDir == "" {
		configDir = "."
	}
	return filepath.Join(configDir, "TriageDeck")
}
