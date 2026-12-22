package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joshknutson/TriageDeck/internal/config"
	"github.com/joshknutson/TriageDeck/internal/dispatch"
	"github.com/joshknutson/TriageDeck/internal/plugins"
	"github.com/joshknutson/TriageDeck/internal/plugins/ado"
	"github.com/joshknutson/TriageDeck/internal/plugins/confluence"
	"github.com/joshknutson/TriageDeck/internal/plugins/datadog"
	"github.com/joshknutson/TriageDeck/internal/plugins/demo"
	"github.com/joshknutson/TriageDeck/internal/plugins/forgejo"
	"github.com/joshknutson/TriageDeck/internal/plugins/github"
	"github.com/joshknutson/TriageDeck/internal/plugins/jira"
	"github.com/joshknutson/TriageDeck/internal/plugins/microsoft365"
	"github.com/joshknutson/TriageDeck/internal/plugins/salesforce"
	"github.com/joshknutson/TriageDeck/internal/scheduler"
	"github.com/joshknutson/TriageDeck/internal/store"
	"github.com/joshknutson/TriageDeck/internal/web"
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
	showVersion := flag.Bool("version", false, "print version information and exit")
	flag.Parse()

	if *showVersion {
		fmt.Fprintf(os.Stdout, "triagedeck %s (commit %s, built %s)\n", version, commit, date)
		return nil
	}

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

	reg := plugins.NewRegistry()
	for _, plugin := range []plugins.Plugin{
		salesforce.New(),
		datadog.New(),
		github.New(),
		ado.New(),
		confluence.New(),
		jira.New(),
		microsoft365.New(),
		forgejo.New(),
		demo.New(),
	} {
		if err := reg.Register(plugin); err != nil {
			return fmt.Errorf("register plugin %q: %w", plugin.ID(), err)
		}
	}

	if *runWizard {
		if err := wizard.Run(os.Stdin, os.Stdout, reg, envStore, cfg.UI.ColumnOrder); err != nil {
			return fmt.Errorf("run Guided Auth wizard: %w", err)
		}
		return nil
	}

	st, err := store.Open(cfg.Database.Path)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			logger.Error("close SQLite store", "error", err)
		}
	}()

	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	dispatcher := dispatch.NewStubDispatcher(logger)
	sched := scheduler.New(reg, st, cfg, envStore, logger)
	if cfg.DemoMode {
		if _, err := sched.TriggerPlugin(ctx, "demo", plugins.SyncModeFull); err != nil {
			return fmt.Errorf("seed demo items: %w", err)
		}
		logger.Info("demo items seeded", "plugin_id", "demo")
	}
	if err := sched.Start(ctx); err != nil {
		return fmt.Errorf("start scheduler: %w", err)
	}
	var initialSyncDone chan struct{}
	defer func() {
		stopSignals()
		<-sched.Stop().Done()
		if initialSyncDone != nil {
			<-initialSyncDone
		}
	}()

	if !cfg.DemoMode {
		initialSyncDone = make(chan struct{})
		go func() {
			defer close(initialSyncDone)
			sched.TriggerAll(ctx, plugins.SyncModeFast)
		}()
	}

	webServer, err := web.NewServer(web.Dependencies{
		Config:     cfg,
		Env:        envStore,
		Store:      st,
		Registry:   reg,
		Scheduler:  sched,
		Dispatcher: dispatcher,
		Logger:     logger,
	})
	if err != nil {
		return fmt.Errorf("create web server: %w", err)
	}
	httpServer := &http.Server{
		Addr:              cfg.Server.Addr,
		Handler:           webServer.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	listener, err := net.Listen("tcp", httpServer.Addr)
	if err != nil {
		return fmt.Errorf("listen on %q: %w", httpServer.Addr, err)
	}

	fmt.Fprintf(os.Stdout,
		"TriageDeck is listening at http://%s\nSetup: http://%s/setup\nDemo Mode: %s\n",
		listener.Addr().String(), listener.Addr().String(), enabledLabel(cfg.DemoMode),
	)
	logger.Info("TriageDeck started",
		"address", listener.Addr().String(),
		"demo_mode", cfg.DemoMode,
	)

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- httpServer.Serve(listener)
	}()

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			_ = httpServer.Close()
			return fmt.Errorf("shut down HTTP server: %w", err)
		}
		if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve HTTP during shutdown: %w", err)
		}
		logger.Info("TriageDeck stopped")
		return nil
	}
}

func enabledLabel(enabled bool) string {
	if enabled {
		return "active"
	}
	return "inactive"
}
