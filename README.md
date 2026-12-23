# TriageDeck

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

TriageDeck is an open-source, single-binary operations dashboard inspired by TweetDeck and [elpulgo/azdo](https://github.com/elpulgo/azdo). Built from scratch in Go, it turns pull requests, support cases, alerts, work items, and knowledge-base activity into one prioritized queue.

Use **Deck View** for source-specific columns or **Unified Inbox** for one aggregated list. TriageDeck keeps Salesforce critical cases first by default.

## Demo mode

Try TriageDeck with locally generated data and no credentials:

```bash
go run ./cmd/triagedeck --demo
```

Open `http://127.0.0.1:3325`.

## Quickstart

Requires Go 1.27 or newer (or download a prebuilt binary / container image below).

### One-Line Install

**Windows (PowerShell):**

```powershell
irm https://raw.githubusercontent.com/joshknutson/TriageDeck/main/scripts/install.ps1 | iex
```

Pass `-Startup -Launch` to the Windows installer options for autostart tray mode!

**macOS / Linux:**

```bash
curl -fsSL https://raw.githubusercontent.com/joshknutson/TriageDeck/main/scripts/install.sh | sh
```

Windows releases include `triagedeck-tray.exe`, a dedicated system tray binary. Use the tray menu's per-user **Start on Windows Login** toggle to enable or disable autostart; TriageDeck also checks GitHub Releases automatically for updates.

```bash
# Install directly via Go
go install github.com/joshknutson/TriageDeck/cmd/triagedeck@latest

# Or build locally from source
go build -o triagedeck ./cmd/triagedeck

# Run with demo data
./triagedeck --demo

# Run with real plugin configuration
./triagedeck
```

### Prebuilt Releases & Docker

- **GitHub Releases:** download `.tar.gz` / `.zip` single binaries or `.deb` / `.rpm` packages from the [Releases](https://github.com/joshknutson/TriageDeck/releases) page (automated via GoReleaser on `v*` tags).
- **Docker / GHCR:**
  ```bash
  docker run -p 3325:3325 -v "$(pwd)/data:/data" ghcr.io/joshknutson/triagedeck:latest
  # Or using Docker Compose:
  docker compose up -d
  ```

### Accessibility & E2E Tests

Run the Go test suite (including structural accessibility checks):

```bash
go test ./...
```

Run the optional Playwright + `@axe-core/playwright` ADA / WCAG 2.1 AA audit suite (Dark & Light modes):

```bash
cd e2e && npm install && npm test
```

Optional guided setup:

```bash
./triagedeck --wizard
```

## Plugins

| Plugin | Documentation |
| --- | --- |
| Salesforce | [internal/plugins/salesforce/README.md](internal/plugins/salesforce/README.md) |
| Datadog | [internal/plugins/datadog/README.md](internal/plugins/datadog/README.md) |
| GitHub | [internal/plugins/github/README.md](internal/plugins/github/README.md) |
| Azure DevOps | [internal/plugins/ado/README.md](internal/plugins/ado/README.md) |
| Confluence | [internal/plugins/confluence/README.md](internal/plugins/confluence/README.md) |
| Jira (disabled by default; toggle on dynamically via `/setup`) | [internal/plugins/jira/README.md](internal/plugins/jira/README.md) |
| Microsoft 365 (disabled by default; toggle on dynamically via `/setup`) | [internal/plugins/microsoft365/README.md](internal/plugins/microsoft365/README.md) |
| Forgejo (disabled by default; toggle on dynamically via `/setup`) | [internal/plugins/forgejo/README.md](internal/plugins/forgejo/README.md) |
| Demo | [internal/plugins/demo/README.md](internal/plugins/demo/README.md) |

## Architecture

- **Single binary:** Go static assets and templates are embedded with `//go:embed`.
- **Local database:** pure-Go SQLite through `modernc.org/sqlite`, with no C compiler or external database required.
- **Dual-cadence sync:** every plugin can define a lightweight `fast_schedule` and a reconciliation `full_schedule` cron expression.
- **Guided auth:** plugin `AuthSpec` metadata drives both the Setup Web UI and the `--wizard` CLI.
- **Two views:** switch between Deck View and Unified Inbox; the default Salesforce-first column order is `salesforce`, `datadog`, `github`, `ado`, `confluence`.
- **Phase 2 Dispatcher:** `dispatch.Dispatcher` is the extension hook for future local-agent and automation workflows.

## Configuration

Copy the examples to start customizing:

```bash
cp config.yaml.example config.yaml
cp .env.example .env
```

`config.yaml` controls server and database paths, UI defaults, column order, plugin enablement, sync schedules, and plugin settings. `.env` stores credentials and additional plugin fields. Existing process environment variables take precedence when TriageDeck starts.

Configuration examples:

- [`config.yaml.example`](config.yaml.example)
- [`.env.example`](.env.example)

## CLI flags

| Flag | Purpose | Default |
| --- | --- | --- |
| `--config` | Path to `config.yaml` | `config.yaml` |
| `--env` | Path to `.env` | `.env` |
| `--addr` | HTTP listen address | `127.0.0.1:3325` |
| `--demo` | Enable locally seeded demo items | `false` |
| `--wizard` | Run guided plugin credential setup and exit | `false` |

## Plugin authoring

Plugins implement `plugins.Plugin` and register themselves in the compiled registry:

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

An implementation follows this shape:

```go
type MyPlugin struct{}

func (*MyPlugin) ID() string          { return "my-plugin" }
func (*MyPlugin) DisplayName() string { return "My Plugin" }
func (*MyPlugin) Description() string { return "Items from my service." }
func (*MyPlugin) Icon() string        { return "MP" }
func (*MyPlugin) AccentColor() string { return "#4F46E5" }

func (*MyPlugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName:     "My Service",
		Summary:          "Create a read-only integration token.",
		TokenURL:         "https://example.com/settings/tokens",
		TokenURLLabel:    "Create token",
		Scopes:           []string{"read:items"},
		Steps:            []string{"Open the token page.", "Create a read-only token.", "Set MY_PLUGIN_TOKEN."},
		EnvKey:           "MY_PLUGIN_TOKEN",
		TokenPlaceholder: "mp_...",
	}
}

func (*MyPlugin) IsConfigured(getenv plugins.EnvLookup) bool {
	return strings.TrimSpace(getenv("MY_PLUGIN_TOKEN")) != ""
}

func (*MyPlugin) Sync(ctx context.Context, mode plugins.SyncMode,
	cfg plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	// Fast mode fetches deltas; Full mode reconciles and may prune missing items.
	return plugins.SyncResult{}, nil
}
```

Register the plugin with `plugins.NewRegistry`, `Register`/`MustRegister`, and add its ID to `config.DefaultColumnOrder` or a deployment's `ui.column_order`.

## License

TriageDeck is licensed under the [MIT License](LICENSE).
