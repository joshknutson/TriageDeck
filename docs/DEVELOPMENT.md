# Developing TriageDeck

This guide covers building TriageDeck from source, running the Go and browser accessibility test suites, and cutting releases.

## Requirements

- **Go 1.27+** (`CGO_ENABLED=0` — no C compiler required)
- **Node.js 22+** *(optional — only needed to run the isolated Playwright ADA & E2E tests under `e2e/`)*

## Project Layout

```text
cmd/
  triagedeck/          # CLI / server binary (+ Windows .syso icons)
  triagedeck-tray/     # Zero-console Windows system tray GUI binary
internal/
  app/                 # Shared runtime lifecycle, plugin registration, update ticker
  config/              # config.yaml loader/saver and atomic .env store
  dispatch/            # Phase 2 Dispatcher interface and logging stub
  plugins/             # Plugin interface + 8 built-in services + demo seed
  scheduler/           # robfig/cron/v3 dual-cadence (fast/full) scheduler
  store/               # Pure-Go SQLite (modernc.org/sqlite) + embedded migrations
  tray/                # Pure-Go Win32 system tray + HKCU startup registry helper
  updater/             # Cached GitHub Releases/tags semver update checker
  web/                 # chi HTTP server, JSON REST API, //go:embed UI & SVG icons
  wizard/              # Optional interactive CLI Guided Auth wizard
scripts/               # One-line installers (install.ps1, install.sh)
e2e/                   # Isolated Playwright + @axe-core/playwright test suite
```

## Building from Source

```bash
# Standard CLI / server binary
go build -o bin/triagedeck ./cmd/triagedeck

# Run directly in Demo Mode
go run ./cmd/triagedeck --demo

# Windows zero-console System Tray binary
make build-tray
# or:
go build -ldflags="-s -w -H=windowsgui" -o bin/triagedeck-tray.exe ./cmd/triagedeck-tray
```

All packages cross-compile cleanly with `CGO_ENABLED=0`:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/triagedeck
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./cmd/triagedeck
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags="-H=windowsgui" ./cmd/triagedeck-tray
```

### Regenerating Windows `.syso` Explorer Icons

If `internal/tray/icon.ico` is updated, regenerate the Windows resource files so File Explorer and Start Menu display the updated icon:

```bash
go run github.com/akavel/rsrc@latest -arch amd64 -ico internal/tray/icon.ico -o cmd/triagedeck/rsrc_windows_amd64.syso
go run github.com/akavel/rsrc@latest -arch arm64 -ico internal/tray/icon.ico -o cmd/triagedeck/rsrc_windows_arm64.syso
go run github.com/akavel/rsrc@latest -arch amd64 -ico internal/tray/icon.ico -o cmd/triagedeck-tray/rsrc_windows_amd64.syso
go run github.com/akavel/rsrc@latest -arch arm64 -ico internal/tray/icon.ico -o cmd/triagedeck-tray/rsrc_windows_arm64.syso
```

## Testing & Accessibility Audits

### Go Unit & Structural A11y Tests

```bash
go vet ./...
go test -v ./...
```

### Playwright ADA (WCAG 2.1 AA), E2E & Markdown/XSS Tests

The browser test suite lives in `e2e/` so `go build ./...` remains completely Node-free. It boots the real Go binary in `--demo` mode with an isolated temp database and verifies:

- Zero **WCAG 2.0 / 2.1 Level A & AA** violations across Deck View, Unified Inbox, Setup & Auth, and expanded Markdown cards in **both Dark and Light modes** (`@axe-core/playwright`).
- Keyboard navigation, skip-to-main-content links, ARIA live regions, and `role="switch"` / `aria-pressed` states.
- Core flows (Salesforce-first column order, Deck/Inbox toggle, Dispatch stub, Dismiss persistence across reload).
- GFM Markdown rendering (tables, nested badge links, `<details>` collapsibles, code blocks) and XSS neutralization.

```bash
cd e2e
npm install
npx playwright install chromium
npm test
```

Or run only the ADA accessibility specs:

```bash
make test-ada
```

## Releases & Packaging

- **CI (`.github/workflows/ci.yml`):** Runs `go vet`, `go build`, `go test`, and the full Playwright ADA/E2E suite on pushes to `main` and pull requests.
- **Releases (`.github/workflows/release.yml` + `.goreleaser.yaml`):** Pushing a `v*` git tag builds and publishes cross-platform archives (`.zip` with both `triagedeck.exe` and `triagedeck-tray.exe` on Windows, `.tar.gz` on macOS/Linux), Linux `.deb`/`.rpm` packages, `checksums.txt`, and multi-arch `linux/amd64,linux/arm64` Docker images to `ghcr.io/joshknutson/triagedeck`.
- **Local GoReleaser dry-run:**
  ```bash
  go run github.com/goreleaser/goreleaser/v2@latest check
  go run github.com/goreleaser/goreleaser/v2@latest release --snapshot --clean
  ```
