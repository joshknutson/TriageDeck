# TriageDeck Copilot Instructions

## Project Overview
TriageDeck is a lightweight, single-binary personal command center and unified queue aggregator written in Go with an embedded zero-build web UI (`//go:embed`) and pure-Go SQLite storage (`modernc.org/sqlite`).

## Core Architectural Rules
1. **Pure Go (`CGO_ENABLED=0`):** Never introduce CGO dependencies. All packages—including SQLite (`modernc.org/sqlite`) and the Windows system tray (`internal/tray/tray_windows.go` via `golang.org/x/sys/windows`)—must cross-compile cleanly for `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, `windows/amd64`, and `windows/arm64` with `CGO_ENABLED=0`.
2. **Zero-Build Embedded Frontend:** Keep `internal/web/templates/` and `internal/web/static/` self-contained with no required Node/npm build step for `go build ./...`.
3. **Security & Secrets:**
   - Never log, echo, or return secret token/key values from API endpoints (only return `field_set` booleans for `Secret: true` fields; `field_values` may only contain `!field.Secret` fields such as URLs/usernames).
   - Never commit `.env`, `config.yaml`, SQLite `*.db` files, or private hostnames/LAN IPs.
   - Any rendered Markdown or external API content in the Web UI must remain XSS-safe (escape HTML first, allow only `http://` or `https://` links).
4. **Plugin Conventions (`internal/plugins/<name>/`):**
   - Implement `plugins.Plugin` with accurate `AuthSpec`, `IsConfigured`, and dual-cadence `Sync` (`fast` vs `full`, setting `PruneMissing: true` on full sync).
   - Include a package `README.md` documenting setup, scopes, environment variables, and schedules.
   - Add unit tests using `net/http/httptest` for live HTTP clients (never hit real external services in `go test`).
5. **Accessibility (ADA / WCAG 2.1 AA):**
   - Preserve `>= 4.5:1` contrast in both Dark and Light themes (`auto` is default).
   - Maintain keyboard accessibility, skip links, semantic landmarks, and ARIA state attributes (`aria-pressed`, `role="switch"`, `aria-live="polite"`).

## Verification Commands
- Go: `go vet ./... && go build ./... && go test ./...`
- ADA / E2E (optional, isolated in `e2e/`): `cd e2e && npm test`
