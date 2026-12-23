package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/joshknutson/TriageDeck/internal/config"
	"github.com/joshknutson/TriageDeck/internal/dispatch"
	"github.com/joshknutson/TriageDeck/internal/loghub"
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
	"github.com/joshknutson/TriageDeck/internal/updater"
	"github.com/joshknutson/TriageDeck/internal/web"
)

type Options struct {
	ConfigPath string
	EnvPath    string
	Addr       string
	DBPath     string
	Version    string
	DemoMode   bool
	Logger     *slog.Logger
}

type Runtime struct {
	addr       string
	demoMode   bool
	httpServer *http.Server
	listener   net.Listener
	scheduler  *scheduler.Scheduler
	store      *store.Store
	updater    *updater.Checker
	serveErr   chan error
	closeOnce  sync.Once
	closeErr   error
}

func BuildRegistry() (*plugins.Registry, error) {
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
			return nil, fmt.Errorf("register plugin %q: %w", plugin.ID(), err)
		}
	}
	return reg, nil
}

func Start(ctx context.Context, opts Options) (*Runtime, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logs := loghub.New(250)
	logger = slog.New(loghub.NewMultiHandler(logger.Handler(), logs))

	cfg, err := config.Load(opts.ConfigPath)
	if err != nil {
		return nil, fmt.Errorf("load configuration: %w", err)
	}
	if opts.Addr != "" {
		cfg.Server.Addr = opts.Addr
	}
	if opts.DBPath != "" {
		cfg.Database.Path = opts.DBPath
	}
	if opts.DemoMode {
		cfg.DemoMode = true
	}

	envStore, err := config.NewEnvStore(opts.EnvPath)
	if err != nil {
		return nil, fmt.Errorf("load environment store: %w", err)
	}
	reg, err := BuildRegistry()
	if err != nil {
		return nil, err
	}
	st, err := store.Open(cfg.Database.Path)
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}

	dispatcher := dispatch.NewStubDispatcher(logger)
	sched := scheduler.New(reg, st, cfg, envStore, logger)
	upd := updater.New(opts.Version)

	if cfg.DemoMode {
		if _, err := sched.TriggerPlugin(ctx, "demo", plugins.SyncModeFull); err != nil {
			_ = st.Close()
			return nil, fmt.Errorf("seed demo items: %w", err)
		}
		logger.Info("demo items seeded", "plugin_id", "demo")
	} else {
		if purged, err := st.PurgeDemoItems(ctx, demo.SeedItemIDs()); err != nil {
			logger.Warn("purge stale demo items", "error", err)
		} else if purged > 0 {
			logger.Info("purged stale demo items", "count", purged)
		}
	}
	if err := sched.Start(ctx); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("start scheduler: %w", err)
	}
	if !cfg.DemoMode {
		go sched.TriggerAll(ctx, plugins.SyncModeFast)
	}

	go func() {
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, _ = upd.Check(checkCtx, false)
	}()
	go func() {
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				_, _ = upd.Check(checkCtx, false)
				cancel()
			case <-ctx.Done():
				return
			}
		}
	}()

	webServer, err := web.NewServer(web.Dependencies{
		Config:     cfg,
		Env:        envStore,
		Store:      st,
		Registry:   reg,
		Scheduler:  sched,
		Dispatcher: dispatcher,
		Logger:     logger,
		Updater:    upd,
		Logs:       logs,
	})
	if err != nil {
		_ = sched.Stop()
		_ = st.Close()
		return nil, fmt.Errorf("create web server: %w", err)
	}
	httpServer := &http.Server{
		Addr:              cfg.Server.Addr,
		Handler:           webServer.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	listener, err := net.Listen("tcp", httpServer.Addr)
	if err != nil {
		_ = sched.Stop()
		_ = st.Close()
		return nil, fmt.Errorf("listen on %q: %w", httpServer.Addr, err)
	}

	rt := &Runtime{
		addr:       listener.Addr().String(),
		demoMode:   cfg.DemoMode,
		httpServer: httpServer,
		listener:   listener,
		scheduler:  sched,
		store:      st,
		updater:    upd,
		serveErr:   make(chan error, 1),
	}
	go func() {
		rt.serveErr <- httpServer.Serve(listener)
	}()
	return rt, nil
}

func (rt *Runtime) URL() string {
	return "http://" + rt.addr
}

func (rt *Runtime) SetupURL() string {
	return rt.URL() + "/setup"
}

func (rt *Runtime) DemoMode() bool {
	return rt.demoMode
}

func (rt *Runtime) SyncNow(ctx context.Context) {
	if rt.demoMode {
		if rt.store != nil {
			items := demo.SeedItems(time.Now().UTC())
			_, _ = rt.store.UpsertItems(ctx, "demo", items, false)
		}
		if rt.scheduler != nil {
			_, _ = rt.scheduler.TriggerPlugin(ctx, "demo", plugins.SyncModeFast)
		}
		return
	}
	rt.scheduler.TriggerAll(ctx, plugins.SyncModeFast)
}

func (rt *Runtime) CheckUpdates(ctx context.Context, force bool) updater.Status {
	if !force {
		return rt.updater.Status()
	}
	status, _ := rt.updater.Check(ctx, force)
	return status
}

func (rt *Runtime) Wait(ctx context.Context) error {
	select {
	case err := <-rt.serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return rt.Close()
		}
		if err != nil {
			closeErr := rt.Close()
			if closeErr != nil {
				return fmt.Errorf("serve HTTP: %w (also failed to shut down: %v)", err, closeErr)
			}
			return fmt.Errorf("serve HTTP: %w", err)
		}
		return rt.Close()
	case <-ctx.Done():
		if err := rt.Close(); err != nil {
			return err
		}
		return nil
	}
}

func (rt *Runtime) Close() error {
	rt.closeOnce.Do(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if rt.httpServer != nil {
			if err := rt.httpServer.Shutdown(shutdownCtx); err != nil {
				_ = rt.httpServer.Close()
				rt.closeErr = fmt.Errorf("shut down HTTP server: %w", err)
			}
		}
		if rt.scheduler != nil {
			done := rt.scheduler.Stop()
			if done != nil {
				<-done.Done()
			}
		}
		if rt.store != nil {
			if err := rt.store.Close(); err != nil && rt.closeErr == nil {
				rt.closeErr = fmt.Errorf("close SQLite store: %w", err)
			}
		}
	})
	return rt.closeErr
}
