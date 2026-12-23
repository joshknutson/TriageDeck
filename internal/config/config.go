package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

// Config represents the root config.yaml structure for TriageDeck.
type Config struct {
	mu         sync.RWMutex
	sourcePath string
	Server     ServerConfig                    `yaml:"server" json:"server"`
	Database   DatabaseConfig                  `yaml:"database" json:"database"`
	UI         UIConfig                        `yaml:"ui" json:"ui"`
	DemoMode   bool                            `yaml:"demo_mode" json:"demo_mode"`
	Plugins    map[string]plugins.PluginConfig `yaml:"plugins" json:"plugins"`
}

// ServerConfig controls HTTP listener settings.
type ServerConfig struct {
	Addr string `yaml:"addr" json:"addr"`
}

// DatabaseConfig controls SQLite storage settings.
type DatabaseConfig struct {
	Path string `yaml:"path" json:"path"`
}

// UIConfig controls dashboard view defaults and Deck column ordering.
type UIConfig struct {
	Title       string   `yaml:"title" json:"title"`
	DefaultView string   `yaml:"default_view" json:"default_view"` // "deck" or "inbox"
	DefaultSort string   `yaml:"default_sort" json:"default_sort"` // "priority", "updated", "due"
	ColumnOrder []string `yaml:"column_order" json:"column_order"`
}

// DefaultColumnOrder places Salesforce first so critical support cases appear leftmost.
var DefaultColumnOrder = []string{
	"salesforce",
	"datadog",
	"github",
	"ado",
	"confluence",
}

// Default returns a sensible baseline configuration.
func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Addr: "127.0.0.1:3325",
		},
		Database: DatabaseConfig{
			Path: "triagedeck.db",
		},
		UI: UIConfig{
			Title:       "TriageDeck",
			DefaultView: "deck",
			DefaultSort: "priority",
			ColumnOrder: append([]string(nil), DefaultColumnOrder...),
		},
		DemoMode: false,
		Plugins: map[string]plugins.PluginConfig{
			"salesforce": {
				Enabled:      true,
				FastSchedule: "*/2 * * * *",
				FullSchedule: "*/30 * * * *",
				Settings: map[string]any{
					"prioritize_p1": true,
				},
			},
			"datadog": {
				Enabled:      true,
				FastSchedule: "*/2 * * * *",
				FullSchedule: "*/30 * * * *",
			},
			"github": {
				Enabled:      true,
				FastSchedule: "*/5 * * * *",
				FullSchedule: "0 * * * *",
				Settings: map[string]any{
					"include_review_requests": true,
					"include_assigned_issues": true,
				},
			},
			"ado": {
				Enabled:      true,
				FastSchedule: "*/5 * * * *",
				FullSchedule: "0 * * * *",
			},
			"confluence": {
				Enabled:      true,
				FastSchedule: "*/10 * * * *",
				FullSchedule: "0 * * * *",
			},
			"jira": {
				Enabled:      false,
				FastSchedule: "*/5 * * * *",
				FullSchedule: "0 * * * *",
			},
			"microsoft365": {
				Enabled:      false,
				FastSchedule: "*/5 * * * *",
				FullSchedule: "*/30 * * * *",
			},
			"forgejo": {
				Enabled:      false,
				FastSchedule: "*/5 * * * *",
				FullSchedule: "0 * * * *",
			},
		},
	}
}

// Load reads config.yaml from path. If path does not exist, returns Default() without error
// so TriageDeck can boot cleanly in demo or first-run mode.
func Load(path string) (*Config, error) {
	cfg := Default()
	if strings.TrimSpace(path) == "" {
		return cfg, nil
	}
	cfg.sourcePath = path

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}

	var parsed Config
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("parse config %q: %w", path, err)
	}

	if parsed.Server.Addr != "" {
		cfg.Server.Addr = parsed.Server.Addr
	}
	if parsed.Database.Path != "" {
		cfg.Database.Path = parsed.Database.Path
	}
	if parsed.UI.Title != "" {
		cfg.UI.Title = parsed.UI.Title
	}
	if parsed.UI.DefaultView == "deck" || parsed.UI.DefaultView == "inbox" {
		cfg.UI.DefaultView = parsed.UI.DefaultView
	}
	if parsed.UI.DefaultSort == "priority" || parsed.UI.DefaultSort == "updated" || parsed.UI.DefaultSort == "due" {
		cfg.UI.DefaultSort = parsed.UI.DefaultSort
	}
	if len(parsed.UI.ColumnOrder) > 0 {
		cfg.UI.ColumnOrder = parsed.UI.ColumnOrder
	}
	cfg.DemoMode = parsed.DemoMode
	if len(parsed.Plugins) > 0 {
		for id, pc := range parsed.Plugins {
			cfg.Plugins[id] = pc
		}
	}

	return cfg, nil
}

// PluginConfigFor returns the configured PluginConfig for id, or a disabled default.
func (c *Config) PluginConfigFor(id string) plugins.PluginConfig {
	if c == nil {
		return plugins.PluginConfig{}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.Plugins == nil {
		return plugins.PluginConfig{}
	}
	if pc, ok := c.Plugins[id]; ok {
		return pc
	}
	return plugins.PluginConfig{}
}

// SetPluginEnabled updates a plugin's enabled state and persists it when loaded from a file.
func (c *Config) SetPluginEnabled(id string, enabled bool) error {
	if c == nil {
		return fmt.Errorf("config is nil")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Plugins == nil {
		c.Plugins = make(map[string]plugins.PluginConfig)
	}
	pc := c.Plugins[id]
	pc.Enabled = enabled
	c.Plugins[id] = pc
	if c.sourcePath == "" {
		return nil
	}

	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	dir := filepath.Dir(c.sourcePath)
	temp, err := os.CreateTemp(dir, ".triagedeck-config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary config: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write temporary config: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temporary config: %w", err)
	}
	if err := os.Rename(tempPath, c.sourcePath); err != nil {
		if runtime.GOOS != "windows" {
			return fmt.Errorf("replace config: %w", err)
		}
		if writeErr := os.WriteFile(c.sourcePath, data, 0o644); writeErr != nil {
			return fmt.Errorf("replace config: rename: %v; direct write: %w", err, writeErr)
		}
	}
	return nil
}
