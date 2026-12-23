<p align="center">
  <img src="internal/web/static/triagedeck-icon.png" alt="TriageDeck icon" width="84" height="84">
</p>

<h1 align="center">TriageDeck</h1>

<p align="center">
  A lightweight, single-binary personal command center and unified queue aggregator.
</p>

<p align="center">
  <a href="https://github.com/joshknutson/TriageDeck/actions/workflows/ci.yml"><img src="https://github.com/joshknutson/TriageDeck/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/joshknutson/TriageDeck/releases"><img src="https://img.shields.io/github/v/release/joshknutson/TriageDeck" alt="Latest Release"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/joshknutson/TriageDeck" alt="Go Version"></a>
  <a href="https://goreportcard.com/report/github.com/joshknutson/TriageDeck"><img src="https://goreportcard.com/badge/github.com/joshknutson/TriageDeck" alt="Go Report Card"></a>
  <a href="https://github.com/joshknutson/TriageDeck/pkgs/container/triagedeck"><img src="https://img.shields.io/badge/Docker-GHCR-2496ED?logo=docker&logoColor=white" alt="Docker GHCR"></a>
  <a href="e2e/tests/ada.spec.ts"><img src="https://img.shields.io/badge/Accessibility-WCAG%202.1%20AA-2ea44f" alt="WCAG 2.1 AA"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue.svg" alt="License: MIT"></a>
</p>

---

Replace a stack of daily browser tabs—support cases, triggered alerts, pull requests, issues, tasks, and flagged emails—with one fast, self-hosted web dashboard backed by a plugin architecture, YAML configuration, and embedded SQLite state.

## Highlights

- **Deck View & Unified Inbox:** Switch between a multi-column board (configurable column order, Salesforce P1 cases leftmost by default) and one aggregated, filterable, sortable inbox.
- **Zero-Setup Single Binary:** One self-contained executable with an embedded web UI and local SQLite database—no external database or runtime dependencies required.
- **Guided Setup (`/setup` & `--wizard`):** Toggle plugins on or off dynamically, follow direct links to provider token pages (with pre-filled permissions where supported), and save credentials locally to `.env`.
- **Dual-Cadence Sync & Local Triage:** Separate fast (urgent delta) and full (reconciliation) schedules preserve your local `active`, `snoozed`, `dismissed`, and `dispatched` states across syncs.
- **Clean Cards & Expandable Markdown:** Scannable 3-line previews by default with expandable GitHub-Flavored Markdown (tables, `<details>` collapsibles, code blocks, and links).
- **Auto / Light / Dark Theme:** Follows your OS preference by default (`auto`) and meets WCAG 2.1 Level AA accessibility in both Dark and Light modes.
- **Windows System Tray App & Update Alerts:** Includes `triagedeck-tray.exe` with a zero-console system tray icon, optional **Start on Windows Login**, and automatic GitHub release update notifications.

## Install

### Windows (PowerShell)

```powershell
irm https://raw.githubusercontent.com/joshknutson/TriageDeck/main/scripts/install.ps1 | iex
```

To also enable **Start on Windows Login** and launch the system tray app immediately:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/joshknutson/TriageDeck/main/scripts/install.ps1))) -Startup -Launch
```

Windows releases include both `triagedeck-tray.exe` (system tray app storing config and data in `%APPDATA%\TriageDeck\`) and `triagedeck.exe` (CLI). You can toggle **Start on Windows Login** anytime from the tray icon's right-click menu.

### macOS & Linux

```bash
curl -fsSL https://raw.githubusercontent.com/joshknutson/TriageDeck/main/scripts/install.sh | sh
```

### Prebuilt Packages & Docker

- **GitHub Releases:** Download `.zip`, `.tar.gz`, `.deb`, or `.rpm` packages (with SHA-256 `checksums.txt`) from [Releases](https://github.com/joshknutson/TriageDeck/releases).
- **Docker / GHCR:**
  ```bash
  docker run -p 3325:3325 -v "$(pwd)/data:/data" ghcr.io/joshknutson/triagedeck:latest
  # Or with Docker Compose:
  docker compose up -d
  ```
- **Go Install:**
  ```bash
  go install github.com/joshknutson/TriageDeck/cmd/triagedeck@latest
  ```

## Try Demo Mode

Explore the dashboard with realistic sample items across all services and zero credentials:

```bash
triagedeck --demo
```

Open `http://127.0.0.1:3325` for the dashboard and `http://127.0.0.1:3325/setup` to toggle plugins and configure credentials.

## Supported Services

Enable or disable any service dynamically from `/setup`.

| Service | Status | Default | What It Aggregates | Setup Guide |
| --- | --- | --- | --- | --- |
| **Salesforce** | Stub (Phase 1) | Enabled | Escalated & P1/Critical support cases | [Guide](internal/plugins/salesforce/README.md) |
| **Datadog** | Stub (Phase 1) | Enabled | Triggered Alert/Warn monitors | [Guide](internal/plugins/datadog/README.md) |
| **GitHub** | **Live** | Enabled | Review-requested PRs, repo/Dependabot PRs, issues, notifications | [Guide](internal/plugins/github/README.md) |
| **Azure DevOps** | Stub (Phase 1) | Enabled | Active PRs needing review & sprint work items | [Guide](internal/plugins/ado/README.md) |
| **Confluence** | Stub (Phase 1) | Enabled | Assigned inline tasks & `@mentions` | [Guide](internal/plugins/confluence/README.md) |
| **Forgejo / Gitea** | **Live** | Toggle in `/setup` | Review-requested PRs, open/Renovate PRs, assigned & repo issues | [Guide](internal/plugins/forgejo/README.md) |
| **Microsoft 365** | **Live** | Toggle in `/setup` | Microsoft To Do tasks, Flagged Outlook emails, Planner tasks | [Guide](internal/plugins/microsoft365/README.md) |
| **Jira** | Stub (Phase 1) | Toggle in `/setup` | Assigned sprint issues, blockers & `@mentions` | [Guide](internal/plugins/jira/README.md) |
| **Demo** | **Live (Seed)** | `--demo` | Sample items across all 8 services (auto-purged in real mode) | [Guide](internal/plugins/demo/README.md) |

## Configuration & CLI Flags

TriageDeck works out of the box with sensible defaults on port `3325`. To customize schedules, column order, or listen port, copy [`config.yaml.example`](config.yaml.example) to `config.yaml` and [`.env.example`](.env.example) to `.env` (or use `/setup` / `triagedeck --wizard`).

| Flag | Purpose | Default |
| --- | --- | --- |
| `--config` | Path to `config.yaml` | `config.yaml` (`%APPDATA%\TriageDeck\` in tray) |
| `--env` | Path to `.env` | `.env` (`%APPDATA%\TriageDeck\` in tray) |
| `--addr` | HTTP listen address & port | `127.0.0.1:3325` |
| `--db` | Path to SQLite database | `triagedeck.db` (`%APPDATA%\TriageDeck\` in tray) |
| `--demo` | Seed local sample items across all services | `false` |
| `--wizard` | Run interactive CLI credential setup and exit (`triagedeck`) | `false` |
| `--tray` | Run with Windows system tray icon (`triagedeck`) | `false` |
| `--open` | Open browser immediately on startup (`triagedeck-tray`) | `false` |
| `--version` | Print version info and exit | `false` |

## Documentation & Contributing

- **Building, Testing & Accessibility Audits:** [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md)
- **Writing a Plugin:** [docs/PLUGIN_AUTHORING.md](docs/PLUGIN_AUTHORING.md)

## License

TriageDeck is licensed under the [MIT License](LICENSE).
