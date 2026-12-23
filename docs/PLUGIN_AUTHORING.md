# Plugin Authoring Guide

TriageDeck plugins are compiled directly into the single binary under `internal/plugins/<name>/` and discovered dynamically by the `/setup` toggle bar and `--wizard` CLI.

## The `plugins.Plugin` Interface

Every plugin implements `plugins.Plugin` from [`internal/plugins/plugin.go`](../internal/plugins/plugin.go):

```go
type Plugin interface {
	ID() string
	DisplayName() string
	Description() string
	Icon() string
	AccentColor() string
	AuthSpec() plugins.AuthSpec
	IsConfigured(getenv plugins.EnvLookup) bool
	Sync(ctx context.Context, mode plugins.SyncMode, cfg plugins.PluginConfig,
		getenv plugins.EnvLookup) (plugins.SyncResult, error)
}
```

### Dual-Cadence Sync Contract

- **`plugins.SyncModeFast` (`fast_schedule`):** Lightweight delta pull for urgent/high-priority items (e.g., review-requested PRs, P1 cases, triggered monitors). Typically returns `PruneMissing: false`.
- **`plugins.SyncModeFull` (`full_schedule`):** Broader reconciliation pass across open items. Return `PruneMissing: true` so SQLite removes items that have been closed/resolved upstream while preserving user triage state (`active`, `snoozed`, `dismissed`, `dispatched`) on remaining items.

## Minimal Plugin Example

```go
package myplugin

import (
	"context"
	"strings"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

type Plugin struct{}

func New() *Plugin { return &Plugin{} }

func (*Plugin) ID() string          { return "myplugin" }
func (*Plugin) DisplayName() string { return "My Service" }
func (*Plugin) Description() string { return "Open work items from My Service." }
func (*Plugin) Icon() string        { return "MS" }
func (*Plugin) AccentColor() string { return "#4F46E5" }

func (*Plugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName:     "My Service",
		Summary:          "Create a read-only personal access token.",
		TokenURL:         "https://example.com/settings/tokens",
		TokenURLLabel:    "Create My Service Token",
		ExtraLinks:       []plugins.AuthLink{}, // Optional secondary links
		Scopes:           []string{"read:items"},
		Steps:            []string{"Open the token page.", "Create a read-only token.", "Paste into MYPLUGIN_TOKEN."},
		EnvKey:           "MYPLUGIN_TOKEN",
		TokenPlaceholder: "ms_...",
		AdditionalFields: []plugins.AuthField{
			{
				EnvKey:      "MYPLUGIN_BASE_URL",
				Label:       "Instance URL",
				Placeholder: "https://myservice.example.com",
				Secret:      false, // Non-secret fields display their saved value in /setup
				Required:    true,
			},
		},
	}
}

func (*Plugin) IsConfigured(getenv plugins.EnvLookup) bool {
	if getenv == nil {
		return false
	}
	return strings.TrimSpace(getenv("MYPLUGIN_TOKEN")) != "" &&
		strings.TrimSpace(getenv("MYPLUGIN_BASE_URL")) != ""
}

func (*Plugin) Sync(ctx context.Context, mode plugins.SyncMode, cfg plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	// Fetch items using net/http and return normalized plugins.Item entries.
	return plugins.SyncResult{
		Items:        nil,
		PruneMissing: mode == plugins.SyncModeFull,
		Message:      "Synced 0 items.",
	}, nil
}
```

## Checklist for Adding a New Plugin

1. **Package & Docs:** Create `internal/plugins/<name>/<name>.go`, `internal/plugins/<name>/<name>_test.go` (using `net/http/httptest`, never real network calls), and `internal/plugins/<name>/README.md`.
2. **Secrets Hygiene:** Set `Secret: true` on any API keys or tokens in `AdditionalFields` (primary `EnvKey` is always treated as secret). Never include raw token values in error messages.
3. **Brand Icon:** Add a crisp SVG at `internal/web/static/icons/<name>.svg` (if omitted, the UI automatically falls back to `Icon()` text). Ensure contrast works in both Dark and Light modes.
4. **Register & Default Config:**
   - Register `<name>.New()` in `BuildRegistry()` inside [`internal/app/app.go`](../internal/app/app.go).
   - Add default `fast_schedule` / `full_schedule` (typically `Enabled: false` for optional plugins) in `Default()` inside [`internal/config/config.go`](../internal/config/config.go).
   - Document environment variables in [`.env.example`](../.env.example) and schedules in [`config.yaml.example`](../config.yaml.example).
5. **Demo Items (Optional):** Add 1–2 realistic sample items in [`internal/plugins/demo/demo.go`](../internal/plugins/demo/demo.go) so toggling the plugin on in `--demo` mode populates its column immediately.

For live reference implementations, see [`internal/plugins/github/`](../internal/plugins/github), [`internal/plugins/forgejo/`](../internal/plugins/forgejo), and [`internal/plugins/microsoft365/`](../internal/plugins/microsoft365).
