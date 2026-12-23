package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/joshknutson/TriageDeck/internal/app"
	"github.com/joshknutson/TriageDeck/internal/config"
	"github.com/joshknutson/TriageDeck/internal/tray"
	"github.com/joshknutson/TriageDeck/internal/wizard"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(logger); err != nil {
		logger.Error("TriageDeck stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	configPath := flag.String("config", "config.yaml", "path to YAML configuration file")
	envPath := flag.String("env", ".env", "path to .env secrets file")
	addr := flag.String("addr", "", "override the server listen address")
	dbPath := flag.String("db", "", "override the SQLite database path")
	demoMode := flag.Bool("demo", false, "enable demo mode and seed sample items")
	runWizard := flag.Bool("wizard", false, "run the interactive Guided Auth setup wizard and exit")
	runTray := flag.Bool("tray", false, "run with the system tray icon on Windows")
	showVersion := flag.Bool("version", false, "print version information and exit")
	flag.Parse()

	if *showVersion {
		fmt.Fprintf(os.Stdout, "triagedeck %s (commit %s, built %s)\n", version, commit, date)
		return nil
	}

	if *runWizard {
		cfg, err := config.Load(*configPath)
		if err != nil {
			return fmt.Errorf("load configuration: %w", err)
		}
		if *addr != "" {
			cfg.Server.Addr = *addr
		}
		if *dbPath != "" {
			cfg.Database.Path = *dbPath
		}
		if *demoMode {
			cfg.DemoMode = true
		}
		envStore, err := config.NewEnvStore(*envPath)
		if err != nil {
			return fmt.Errorf("load environment store: %w", err)
		}
		reg, err := app.BuildRegistry()
		if err != nil {
			return err
		}
		if err := wizard.Run(os.Stdin, os.Stdout, reg, envStore, cfg.UI.ColumnOrder); err != nil {
			return fmt.Errorf("run Guided Auth wizard: %w", err)
		}
		return nil
	}

	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	rt, err := app.Start(ctx, app.Options{
		ConfigPath: *configPath,
		EnvPath:    *envPath,
		Addr:       *addr,
		DBPath:     *dbPath,
		Version:    version,
		DemoMode:   *demoMode,
		Logger:     logger,
	})
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stdout,
		"TriageDeck is listening at http://%s\nSetup: http://%s/setup\nDemo Mode: %s\n",
		rt.URL()[7:], rt.URL()[7:], enabledLabel(rt.DemoMode()),
	)
	logger.Info("TriageDeck started",
		"address", rt.URL()[7:],
		"demo_mode", rt.DemoMode(),
	)

	if *runTray {
		var lastSnapshot tray.QueueSnapshot
		err = tray.Run(ctx, tray.Options{
			Title:     "TriageDeck",
			Tooltip:   "TriageDeck",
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
			OnQuit: stopSignals,
		})
		closeErr := rt.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
	return rt.Wait(ctx)
}

func enabledLabel(enabled bool) string {
	if enabled {
		return "active"
	}
	return "inactive"
}
