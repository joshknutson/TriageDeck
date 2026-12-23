package plugins

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Priority represents normalized urgency across all plugins.
type Priority string

const (
	PriorityCritical Priority = "critical"
	PriorityHigh     Priority = "high"
	PriorityMedium   Priority = "medium"
	PriorityLow      Priority = "low"
	PriorityInfo     Priority = "info"
)

// Weight returns a numeric sort weight where higher is more urgent.
func (p Priority) Weight() int {
	switch Priority(strings.ToLower(string(p))) {
	case PriorityCritical:
		return 500
	case PriorityHigh:
		return 400
	case PriorityMedium:
		return 300
	case PriorityLow:
		return 200
	case PriorityInfo:
		return 100
	default:
		return 0
	}
}

// NormalizePriority returns a valid Priority, defaulting to PriorityMedium.
func NormalizePriority(raw string) Priority {
	switch Priority(strings.ToLower(strings.TrimSpace(raw))) {
	case PriorityCritical:
		return PriorityCritical
	case PriorityHigh:
		return PriorityHigh
	case PriorityMedium:
		return PriorityMedium
	case PriorityLow:
		return PriorityLow
	case PriorityInfo:
		return PriorityInfo
	default:
		return PriorityMedium
	}
}

// TriageState tracks user triage decisions persisted in SQLite.
type TriageState string

const (
	StateActive     TriageState = "active"
	StateSnoozed    TriageState = "snoozed"
	StateDismissed  TriageState = "dismissed"
	StateDispatched TriageState = "dispatched"
)

// ValidTriageState reports whether s is a supported triage state.
func ValidTriageState(s TriageState) bool {
	switch s {
	case StateActive, StateSnoozed, StateDismissed, StateDispatched:
		return true
	default:
		return false
	}
}

// SyncMode selects between lightweight delta syncs and full reconciliation syncs.
type SyncMode string

const (
	SyncModeFast SyncMode = "fast"
	SyncModeFull SyncMode = "full"
)

// Item is the unified queue item stored in SQLite and rendered in Deck & Inbox views.
type Item struct {
	ID              string            `json:"id"`
	PluginID        string            `json:"plugin_id"`
	ExternalID      string            `json:"external_id"`
	Title           string            `json:"title"`
	Summary         string            `json:"summary"`
	URL             string            `json:"url"`
	Author          string            `json:"author"`
	Kind            string            `json:"kind"` // e.g. "pr_review", "issue", "case", "alert", "task"
	Priority        Priority          `json:"priority"`
	Status          string            `json:"status"` // source status, e.g. "open", "escalated", "alert"
	Labels          []string          `json:"labels"`
	TriageState     TriageState       `json:"triage_state"`
	SnoozedUntil    *time.Time        `json:"snoozed_until,omitempty"`
	DueAt           *time.Time        `json:"due_at,omitempty"`
	SourceUpdatedAt time.Time         `json:"source_updated_at"`
	FirstSeenAt     time.Time         `json:"first_seen_at"`
	LastSyncedAt    time.Time         `json:"last_synced_at"`
	DispatchSummary string            `json:"dispatch_summary,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
}

// MakeItemID creates a stable composite primary key from plugin ID and external ID.
func MakeItemID(pluginID, externalID string) string {
	return fmt.Sprintf("%s:%s", strings.TrimSpace(pluginID), strings.TrimSpace(externalID))
}

// AuthField describes an additional environment variable required or optional for a plugin.
type AuthField struct {
	EnvKey      string `json:"env_key"`
	Label       string `json:"label"`
	Placeholder string `json:"placeholder"`
	Secret      bool   `json:"secret"`
	Required    bool   `json:"required"`
	Pickable    bool   `json:"pickable,omitempty"`
	HelpText    string `json:"help_text,omitempty"`
}

// FieldOption is a live selectable value discovered from a connected provider.
type FieldOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Hint  string `json:"hint,omitempty"`
}

// FieldOptionProvider is optionally implemented by plugins that can list
// dynamic choices for pickable setup fields (List Views, Projects, Repos, States).
type FieldOptionProvider interface {
	ListFieldOptions(ctx context.Context, envKey string, getenv EnvLookup) ([]FieldOption, error)
}

type AuthLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// AuthSpec describes guided authentication instructions exposed in the Web UI and CLI wizard.
type AuthSpec struct {
	ProviderName     string      `json:"provider_name"`
	Summary          string      `json:"summary"`
	TokenURL         string      `json:"token_url"`
	TokenURLLabel    string      `json:"token_url_label"`
	Scopes           []string    `json:"scopes"`
	Steps            []string    `json:"steps"`
	EnvKey           string      `json:"env_key"`
	TokenPlaceholder string      `json:"token_placeholder,omitempty"`
	AdditionalFields []AuthField `json:"additional_fields,omitempty"`
	ExtraLinks       []AuthLink  `json:"extra_links,omitempty"`
}

// RequiredEnvKeys returns all required environment variable names declared by AuthSpec.
func (a AuthSpec) RequiredEnvKeys() []string {
	var keys []string
	if a.EnvKey != "" {
		keys = append(keys, a.EnvKey)
	}
	for _, f := range a.AdditionalFields {
		if f.Required && f.EnvKey != "" {
			keys = append(keys, f.EnvKey)
		}
	}
	return keys
}

// PluginConfig holds runtime settings passed to a plugin during Sync.
type PluginConfig struct {
	Enabled      bool           `json:"enabled" yaml:"enabled"`
	FastSchedule string         `json:"fast_schedule" yaml:"fast_schedule"`
	FullSchedule string         `json:"full_schedule" yaml:"full_schedule"`
	Settings     map[string]any `json:"settings,omitempty" yaml:"settings,omitempty"`
}

// SettingString reads a string setting from cfg.Settings with a fallback default.
func (c PluginConfig) SettingString(key, fallback string) string {
	if c.Settings == nil {
		return fallback
	}
	raw, ok := c.Settings[key]
	if !ok || raw == nil {
		return fallback
	}
	if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	return fallback
}

// SettingInt reads an integer setting from cfg.Settings with a fallback default.
func (c PluginConfig) SettingInt(key string, fallback int) int {
	if c.Settings == nil {
		return fallback
	}
	raw, ok := c.Settings[key]
	if !ok || raw == nil {
		return fallback
	}
	switch v := raw.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return fallback
	}
}

// SyncResult is returned by Plugin.Sync.
type SyncResult struct {
	Items []Item `json:"items"`
	// PruneMissing indicates that active items for this plugin not present in Items
	// should be removed/reconciled during a full sync.
	PruneMissing bool   `json:"prune_missing"`
	Message      string `json:"message,omitempty"`
}

// EnvLookup resolves environment variables (backed by OS env + .env).
type EnvLookup func(key string) string

// Plugin is the core interface implemented by every compiled-in TriageDeck plugin.
type Plugin interface {
	// ID returns the unique lowercase identifier used in config.yaml and SQLite (e.g. "github").
	ID() string
	// DisplayName returns the human-friendly name shown in column headers and settings.
	DisplayName() string
	// Description briefly describes what items this plugin aggregates.
	Description() string
	// Icon returns a short icon token or emoji for the UI header.
	Icon() string
	// AccentColor returns a CSS hex color used for subtle column accents.
	AccentColor() string
	// AuthSpec returns guided authentication metadata for the Web UI and CLI wizard.
	AuthSpec() AuthSpec
	// IsConfigured reports whether required credentials are present.
	IsConfigured(getenv EnvLookup) bool
	// Sync fetches items using either fast (delta/high-priority) or full (reconciliation) cadence.
	Sync(ctx context.Context, mode SyncMode, cfg PluginConfig, getenv EnvLookup) (SyncResult, error)
}

// Registry holds all registered plugins.
type Registry struct {
	mu      sync.RWMutex
	plugins map[string]Plugin
}

// NewRegistry creates an empty plugin registry.
func NewRegistry() *Registry {
	return &Registry{
		plugins: make(map[string]Plugin),
	}
}

// Register adds a plugin to the registry. Returns an error if the ID is empty or duplicate.
func (r *Registry) Register(p Plugin) error {
	if p == nil {
		return fmt.Errorf("cannot register nil plugin")
	}
	id := strings.TrimSpace(p.ID())
	if id == "" {
		return fmt.Errorf("plugin ID cannot be empty")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.plugins[id]; exists {
		return fmt.Errorf("plugin %q already registered", id)
	}
	r.plugins[id] = p
	return nil
}

// MustRegister registers a plugin and panics on error.
func (r *Registry) MustRegister(p Plugin) {
	if err := r.Register(p); err != nil {
		panic(err)
	}
}

// Get retrieves a plugin by ID.
func (r *Registry) Get(id string) (Plugin, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.plugins[id]
	return p, ok
}

// List returns all registered plugins sorted by ID.
func (r *Registry) List() []Plugin {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Plugin, 0, len(r.plugins))
	for _, p := range r.plugins {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID() < out[j].ID()
	})
	return out
}

// Ordered returns plugins ordered according to preferredOrder, followed by any remaining plugins sorted by ID.
func (r *Registry) Ordered(preferredOrder []string) []Plugin {
	r.mu.RLock()
	defer r.mu.RUnlock()

	seen := make(map[string]bool, len(r.plugins))
	out := make([]Plugin, 0, len(r.plugins))
	for _, id := range preferredOrder {
		if p, ok := r.plugins[id]; ok && !seen[id] {
			out = append(out, p)
			seen[id] = true
		}
	}
	var rest []Plugin
	for id, p := range r.plugins {
		if !seen[id] {
			rest = append(rest, p)
		}
	}
	sort.Slice(rest, func(i, j int) bool {
		return rest[i].ID() < rest[j].ID()
	})
	return append(out, rest...)
}
