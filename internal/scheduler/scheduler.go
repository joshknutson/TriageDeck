package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/joshknutson/TriageDeck/internal/config"
	"github.com/joshknutson/TriageDeck/internal/plugins"
	"github.com/joshknutson/TriageDeck/internal/store"
	"github.com/robfig/cron/v3"
)

// ScheduleInfo describes the configured cadences and their next executions.
type ScheduleInfo struct {
	FastSchedule string
	FullSchedule string
	NextFastRun  *time.Time
	NextFullRun  *time.Time
}

// Scheduler runs fast and full synchronization jobs for enabled plugins.
type Scheduler struct {
	reg    *plugins.Registry
	store  *store.Store
	cfg    *config.Config
	env    *config.EnvStore
	logger *slog.Logger

	mu        sync.Mutex
	cron      *cron.Cron
	started   bool
	runCtx    context.Context
	cancel    context.CancelFunc
	stopCh    chan struct{}
	stopOnce  sync.Once
	schedules map[string]ScheduleInfo
	entries   map[string][2]cron.EntryID

	pluginLocksMu sync.Mutex
	pluginLocks   map[string]*sync.Mutex

	onSyncComplete func(ctx context.Context, pluginID string, mode plugins.SyncMode)
}

// New constructs a scheduler for the supplied plugin registry and services.
func New(reg *plugins.Registry, st *store.Store, cfg *config.Config, env *config.EnvStore, logger *slog.Logger) *Scheduler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{
		reg:         reg,
		store:       st,
		cfg:         cfg,
		env:         env,
		logger:      logger,
		schedules:   make(map[string]ScheduleInfo),
		entries:     make(map[string][2]cron.EntryID),
		pluginLocks: make(map[string]*sync.Mutex),
	}
}

func (s *Scheduler) SetOnSyncComplete(fn func(ctx context.Context, pluginID string, mode plugins.SyncMode)) {
	s.mu.Lock()
	s.onSyncComplete = fn
	s.mu.Unlock()
}

// Start registers and starts the fast and full jobs for every enabled plugin.
func (s *Scheduler) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("scheduler has already been started")
	}
	if s.reg == nil {
		return errors.New("scheduler plugin registry is nil")
	}
	if s.store == nil {
		return errors.New("scheduler store is nil")
	}

	c := cron.New()
	type pendingJob struct {
		plugin plugins.Plugin
		mode   plugins.SyncMode
		spec   string
	}
	jobs := make([]pendingJob, 0)
	schedules := make(map[string]ScheduleInfo)
	for _, plugin := range s.reg.List() {
		pc := s.cfg.PluginConfigFor(plugin.ID())
		if !pc.Enabled {
			continue
		}
		info := ScheduleInfo{FastSchedule: pc.FastSchedule, FullSchedule: pc.FullSchedule}
		for _, cadence := range []struct {
			mode plugins.SyncMode
			spec string
		}{{plugins.SyncModeFast, pc.FastSchedule}, {plugins.SyncModeFull, pc.FullSchedule}} {
			if strings.TrimSpace(cadence.spec) == "" {
				continue
			}
			if _, err := cron.ParseStandard(cadence.spec); err != nil {
				return fmt.Errorf("invalid %s schedule for plugin %q: %w", cadence.mode, plugin.ID(), err)
			}
			jobs = append(jobs, pendingJob{plugin: plugin, mode: cadence.mode, spec: cadence.spec})
		}
		schedules[plugin.ID()] = info
	}
	for _, job := range jobs {
		pluginID, mode := job.plugin.ID(), job.mode
		entryID, err := c.AddFunc(job.spec, func() {
			if _, err := s.TriggerPlugin(s.runContext(), pluginID, mode); err != nil {
				s.logger.Error("scheduled plugin sync failed", "plugin_id", pluginID, "mode", mode, "error", err)
			}
		})
		if err != nil {
			return fmt.Errorf("register %s schedule for plugin %q: %w", mode, pluginID, err)
		}
		pair := s.entries[pluginID]
		if mode == plugins.SyncModeFast {
			pair[0] = entryID
		} else {
			pair[1] = entryID
		}
		s.entries[pluginID] = pair
	}

	s.schedules = schedules
	s.runCtx, s.cancel = context.WithCancel(ctx)
	s.stopCh = make(chan struct{})
	s.stopOnce = sync.Once{}
	s.cron = c
	s.started = true
	c.Start()
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Stop()
		case <-s.stopCh:
		}
	}()
	return nil
}

func (s *Scheduler) runContext() context.Context {
	s.mu.Lock()
	ctx := s.runCtx
	s.mu.Unlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// Stop stops future cron invocations and returns a context that completes when
// already-running cron jobs finish.
func (s *Scheduler) Stop() context.Context {
	s.mu.Lock()
	c, cancel, stopCh := s.cron, s.cancel, s.stopCh
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if stopCh != nil {
		s.stopOnce.Do(func() { close(stopCh) })
	}
	if c == nil {
		return context.Background()
	}
	return c.Stop()
}

// TriggerPlugin synchronizes a single plugin immediately.
func (s *Scheduler) TriggerPlugin(ctx context.Context, pluginID string, mode plugins.SyncMode) (plugins.SyncResult, error) {
	if mode != plugins.SyncModeFast && mode != plugins.SyncModeFull {
		return plugins.SyncResult{}, fmt.Errorf("unsupported sync mode %q", mode)
	}
	if s.reg == nil {
		return plugins.SyncResult{}, errors.New("scheduler plugin registry is nil")
	}
	if s.store == nil {
		return plugins.SyncResult{}, errors.New("scheduler store is nil")
	}
	p, ok := s.reg.Get(pluginID)
	if !ok {
		return plugins.SyncResult{}, fmt.Errorf("plugin %q is not registered", pluginID)
	}
	lock := s.pluginLock(pluginID)
	lock.Lock()
	defer lock.Unlock()

	getenv := s.envLookup()
	if !p.IsConfigured(getenv) {
		s.logger.Info("plugin sync skipped: not configured", "plugin_id", pluginID, "mode", mode)
		return plugins.SyncResult{}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.logger.Info("plugin sync started", "plugin_id", pluginID, "mode", mode)
	start := time.Now()
	result, syncErr := p.Sync(ctx, mode, s.cfg.PluginConfigFor(pluginID), getenv)
	if syncErr != nil {
		s.logger.Error("plugin sync failed", "plugin_id", pluginID, "mode", mode, "error", syncErr.Error(), "duration_ms", time.Since(start).Milliseconds())
		if err := s.store.RecordSyncResult(ctx, pluginID, mode, 0, result.Message, syncErr); err != nil {
			return result, errors.Join(syncErr, err)
		}
		return result, syncErr
	}

	groups := map[string][]plugins.Item{pluginID: {}}
	for _, item := range result.Items {
		id := item.PluginID
		if id == "" {
			id = pluginID
			item.PluginID = id
		}
		groups[id] = append(groups[id], item)
	}
	groupIDs := make([]string, 0, len(groups))
	for id := range groups {
		groupIDs = append(groupIDs, id)
	}
	sort.Strings(groupIDs)
	for _, id := range groupIDs {
		if _, err := s.store.UpsertItems(ctx, id, groups[id], result.PruneMissing); err != nil {
			return result, fmt.Errorf("store items from plugin %q for %q: %w", pluginID, id, err)
		}
	}
	if err := s.store.RecordSyncResult(ctx, pluginID, mode, len(result.Items), result.Message, nil); err != nil {
		return result, err
	}
	s.mu.Lock()
	onSyncComplete := s.onSyncComplete
	s.mu.Unlock()
	if onSyncComplete != nil {
		go onSyncComplete(ctx, pluginID, mode)
	}
	s.logger.Info("plugin sync completed", "plugin_id", pluginID, "mode", mode, "items", len(result.Items), "message", result.Message, "duration_ms", time.Since(start).Milliseconds())
	return result, nil
}

// TriggerAll synchronizes every enabled and configured plugin.
func (s *Scheduler) TriggerAll(ctx context.Context, mode plugins.SyncMode) {
	if s.reg == nil {
		s.logger.Error("cannot trigger plugins: registry is nil")
		return
	}
	var wg sync.WaitGroup
	for _, p := range s.reg.List() {
		if !s.cfg.PluginConfigFor(p.ID()).Enabled || !p.IsConfigured(s.envLookup()) {
			continue
		}
		pluginID := p.ID()
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.TriggerPlugin(ctx, pluginID, mode); err != nil {
				s.logger.Error("plugin sync failed", "plugin_id", pluginID, "mode", mode, "error", err)
			}
		}()
	}
	wg.Wait()
}

// NextRuns reports schedules and their next cron execution times.
func (s *Scheduler) NextRuns() map[string]ScheduleInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make(map[string]ScheduleInfo, len(s.schedules))
	for pluginID, info := range s.schedules {
		pair := s.entries[pluginID]
		if s.cron != nil {
			if pair[0] != 0 {
				if next := s.cron.Entry(pair[0]).Next; !next.IsZero() {
					t := next
					info.NextFastRun = &t
				}
			}
			if pair[1] != 0 {
				if next := s.cron.Entry(pair[1]).Next; !next.IsZero() {
					t := next
					info.NextFullRun = &t
				}
			}
		}
		result[pluginID] = info
	}
	return result
}

func (s *Scheduler) pluginLock(pluginID string) *sync.Mutex {
	s.pluginLocksMu.Lock()
	defer s.pluginLocksMu.Unlock()
	lock := s.pluginLocks[pluginID]
	if lock == nil {
		lock = &sync.Mutex{}
		s.pluginLocks[pluginID] = lock
	}
	return lock
}

func (s *Scheduler) envLookup() plugins.EnvLookup {
	if s.env == nil {
		return func(string) string { return "" }
	}
	return s.env.Get
}
