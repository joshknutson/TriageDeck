package tray

import (
	"os"
	"path/filepath"
)

type UpdateStatus struct {
	Label      string
	ReleaseURL string
	Available  bool
}

type Options struct {
	Title         string
	Tooltip       string
	AppURL        string
	SetupURL      string
	OnSyncNow     func()
	OnCheckUpdates func(force bool) UpdateStatus
	OnQuit        func()
}

// DefaultDataDir returns TriageDeck's per-user configuration directory.
func DefaultDataDir() string {
	configDir, err := os.UserConfigDir()
	if err != nil || configDir == "" {
		configDir = "."
	}
	return filepath.Join(configDir, "TriageDeck")
}
