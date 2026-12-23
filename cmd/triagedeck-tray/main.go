package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/joshknutson/TriageDeck/internal/app"
	"github.com/joshknutson/TriageDeck/internal/tray"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(logger); err != nil {
		logger.Error("TriageDeck tray stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	configFlag := flag.String("config", "", "path to YAML configuration file")
	envFlag := flag.String("env", "", "path to .env secrets file")
	addr := flag.String("addr", "", "override the server listen address")
	dbFlag := flag.String("db", "", "override the SQLite database path")
	demoMode := flag.Bool("demo", false, "enable demo mode and seed sample items")
	openBrowser := flag.Bool("open", false, "open TriageDeck in the browser at startup")
	showVersion := flag.Bool("version", false, "print version information and exit")
	flag.Parse()

	if *showVersion {
		fmt.Fprintf(os.Stdout, "triagedeck-tray %s (commit %s, built %s)\n", version, commit, date)
		return nil
	}

	dataDir := tray.DefaultDataDir()
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return fmt.Errorf("create TriageDeck data directory: %w", err)
	}
	configPath := *configFlag
	if configPath == "" {
		configPath = filepath.Join(dataDir, "config.yaml")
	}
	envPath := *envFlag
	if envPath == "" {
		envPath = filepath.Join(dataDir, ".env")
	}
	dbPath := *dbFlag
	if dbPath == "" {
		dbPath = filepath.Join(dataDir, "triagedeck.db")
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	rt, err := app.Start(ctx, app.Options{
		ConfigPath: configPath,
		EnvPath:    envPath,
		Addr:       *addr,
		DBPath:     dbPath,
		Version:    version,
		DemoMode:   *demoMode,
		Logger:     logger,
	})
	if err != nil {
		return err
	}
	if *openBrowser {
		_ = tray.OpenBrowser(rt.URL())
	}

	var lastSnapshot tray.QueueSnapshot
	err = tray.Run(ctx, tray.Options{
		Title:     "TriageDeck",
		Tooltip:   trayTooltip(version),
		AppURL:    rt.URL(),
		SetupURL:  rt.SetupURL(),
		OnSyncNow: func() { rt.SyncNow(context.Background()) },
		OnCheckUpdates: func(force bool) tray.UpdateStatus {
			status := rt.CheckUpdates(context.Background(), force)
			return tray.UpdateStatus{
				Label: status.LatestVersion, ReleaseURL: status.ReleaseURL,
				Available: status.UpdateAvailable,
			}
		},
		OnPollQueue: func(pollCtx context.Context) tray.QueueSnapshot {
			items, err := rt.ActiveItems(pollCtx)
			if err != nil {
				logger.Error("poll active queue for tray", "error", err)
				return lastSnapshot
			}
			snapshot := tray.QueueSnapshot{ActiveCount: len(items)}
			for _, item := range items {
				snapshot.Items = append(snapshot.Items, tray.QueueItem{
					ID: item.ID, PluginID: item.PluginID, Title: item.Title, Priority: string(item.Priority),
				})
				if string(item.Priority) == "critical" {
					snapshot.CriticalCount++
				}
			}
			lastSnapshot = snapshot
			return snapshot
		},
		OnQuit: cancel,
	})
	closeErr := rt.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func trayTooltip(version string) string {
	if version == "" || version == "dev" {
		return "TriageDeck (dev)"
	}
	return "TriageDeck v" + strings.TrimPrefix(version, "v")
}
