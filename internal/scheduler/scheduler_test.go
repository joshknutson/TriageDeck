package scheduler

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joshknutson/TriageDeck/internal/config"
	"github.com/joshknutson/TriageDeck/internal/loghub"
	"github.com/joshknutson/TriageDeck/internal/plugins"
	"github.com/joshknutson/TriageDeck/internal/store"
)

type fakePlugin struct {
	configured bool
	items      []plugins.Item
	started    chan plugins.SyncMode
	release    chan struct{}
	current    atomic.Int32
	maximum    atomic.Int32
	calls      atomic.Int32
}

func (*fakePlugin) ID() string                            { return "fake" }
func (*fakePlugin) DisplayName() string                   { return "Fake" }
func (*fakePlugin) Description() string                   { return "fake plugin" }
func (*fakePlugin) Icon() string                          { return "F" }
func (*fakePlugin) AccentColor() string                   { return "#000000" }
func (*fakePlugin) AuthSpec() plugins.AuthSpec            { return plugins.AuthSpec{} }
func (p *fakePlugin) IsConfigured(plugins.EnvLookup) bool { return p.configured }
func (p *fakePlugin) Sync(_ context.Context, mode plugins.SyncMode, _ plugins.PluginConfig, _ plugins.EnvLookup) (plugins.SyncResult, error) {
	active := p.current.Add(1)
	defer p.current.Add(-1)
	for {
		maximum := p.maximum.Load()
		if active <= maximum || p.maximum.CompareAndSwap(maximum, active) {
			break
		}
	}
	p.calls.Add(1)
	if p.started != nil {
		p.started <- mode
	}
	if p.release != nil {
		<-p.release
	}
	now := time.Now().UTC()
	item := plugins.Item{
		ID:              plugins.MakeItemID("fake", "one"),
		PluginID:        "fake",
		ExternalID:      "one",
		Title:           "fake item",
		Priority:        plugins.PriorityHigh,
		Status:          "open",
		SourceUpdatedAt: now,
		LastSyncedAt:    now,
	}
	items := []plugins.Item{item}
	if p.items != nil {
		items = p.items
	}
	return plugins.SyncResult{Items: items, PruneMissing: mode == plugins.SyncModeFull, Message: string(mode) + " complete"}, nil
}

func newSchedulerTest(t *testing.T, p *fakePlugin) (*Scheduler, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	reg := plugins.NewRegistry()
	reg.MustRegister(p)
	cfg := &config.Config{Plugins: map[string]plugins.PluginConfig{
		"fake": {Enabled: true, FastSchedule: "*/5 * * * *", FullSchedule: "0 * * * *"},
	}}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(reg, st, cfg, nil, logger), st
}

func TestTriggerPluginUpdatesFastAndFullWatermarks(t *testing.T) {
	p := &fakePlugin{configured: true}
	scheduler, st := newSchedulerTest(t, p)
	ctx := context.Background()

	if _, err := scheduler.TriggerPlugin(ctx, "fake", plugins.SyncModeFast); err != nil {
		t.Fatal(err)
	}
	if _, err := scheduler.TriggerPlugin(ctx, "fake", plugins.SyncModeFull); err != nil {
		t.Fatal(err)
	}
	states, err := st.GetSyncStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state := states["fake"]
	if state.LastFastSync == nil || state.LastFullSync == nil {
		t.Fatalf("fast and full watermarks were not both recorded: %+v", state)
	}
	if state.ItemCount != 1 || state.LastMessage != "full complete" {
		t.Fatalf("sync state does not reflect last full sync: %+v", state)
	}
	if count, err := st.CountItems(ctx); err != nil || count != 1 {
		t.Fatalf("stored item count = %d, %v; want 1", count, err)
	}
}

func TestTriggerPluginSkipsUnconfiguredPlugin(t *testing.T) {
	p := &fakePlugin{configured: false}
	scheduler, st := newSchedulerTest(t, p)
	logs := loghub.New(10)
	scheduler.logger = slog.New(loghub.NewMultiHandler(nil, logs))
	result, err := scheduler.TriggerPlugin(context.Background(), "fake", plugins.SyncModeFast)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 0 || p.calls.Load() != 0 {
		t.Fatalf("unconfigured plugin was invoked: result=%+v calls=%d", result, p.calls.Load())
	}
	states, err := st.GetSyncStates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 0 {
		t.Fatalf("unconfigured plugin should not record a sync: %+v", states)
	}
	entries := logs.Entries("fake")
	if len(entries) != 1 || entries[0].Message != "plugin sync skipped: not configured" {
		t.Fatalf("skip log entries = %+v", entries)
	}
}

func TestTriggerPluginLogsSyncLifecycle(t *testing.T) {
	p := &fakePlugin{configured: true}
	scheduler, _ := newSchedulerTest(t, p)
	logs := loghub.New(10)
	scheduler.logger = slog.New(loghub.NewMultiHandler(nil, logs))

	if _, err := scheduler.TriggerPlugin(context.Background(), "fake", plugins.SyncModeFast); err != nil {
		t.Fatal(err)
	}
	entries := logs.Entries("fake")
	if len(entries) != 2 || entries[0].Message != "plugin sync started" || entries[1].Message != "plugin sync completed" {
		t.Fatalf("sync lifecycle logs = %+v", entries)
	}
	if entries[0].Attrs["mode"] != plugins.SyncModeFast || entries[1].Attrs["items"] != int64(1) {
		t.Fatalf("sync log attributes = %+v", entries)
	}
}

func TestTriggerPluginGroupsItemsByServicePluginID(t *testing.T) {
	now := time.Now().UTC()
	serviceItem := plugins.Item{
		ID:              plugins.MakeItemID("salesforce", "case-1"),
		PluginID:        "salesforce",
		ExternalID:      "case-1",
		Title:           "Seeded case",
		Priority:        plugins.PriorityHigh,
		SourceUpdatedAt: now,
		LastSyncedAt:    now,
	}
	p := &fakePlugin{configured: true, items: []plugins.Item{serviceItem}}
	scheduler, st := newSchedulerTest(t, p)
	if _, err := scheduler.TriggerPlugin(context.Background(), "fake", plugins.SyncModeFast); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetItem(context.Background(), serviceItem.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.PluginID != "salesforce" {
		t.Fatalf("stored plugin ID = %q, want salesforce", got.PluginID)
	}
}

func TestFastAndFullSyncsDoNotOverlap(t *testing.T) {
	p := &fakePlugin{
		configured: true,
		started:    make(chan plugins.SyncMode, 2),
		release:    make(chan struct{}),
	}
	scheduler, _ := newSchedulerTest(t, p)
	results := make(chan error, 2)
	go func() {
		_, err := scheduler.TriggerPlugin(context.Background(), "fake", plugins.SyncModeFast)
		results <- err
	}()
	firstMode := <-p.started
	go func() {
		_, err := scheduler.TriggerPlugin(context.Background(), "fake", plugins.SyncModeFull)
		results <- err
	}()

	select {
	case mode := <-p.started:
		t.Fatalf("second sync %q began before first completed", mode)
	case <-time.After(50 * time.Millisecond):
	}
	p.release <- struct{}{}
	secondMode := <-p.started
	if firstMode == secondMode {
		t.Fatalf("expected different sync modes, got %q twice", firstMode)
	}
	p.release <- struct{}{}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if got := p.maximum.Load(); got != 1 {
		t.Fatalf("maximum concurrent plugin syncs = %d, want 1", got)
	}
}

func TestStartRegistersBothSchedules(t *testing.T) {
	p := &fakePlugin{configured: true}
	scheduler, _ := newSchedulerTest(t, p)
	if err := scheduler.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	info := scheduler.NextRuns()["fake"]
	if info.FastSchedule != "*/5 * * * *" || info.FullSchedule != "0 * * * *" {
		t.Fatalf("schedule strings = %+v", info)
	}
	if info.NextFastRun == nil || info.NextFullRun == nil {
		t.Fatalf("next cron runs are missing: %+v", info)
	}
	done := scheduler.Stop()
	select {
	case <-done.Done():
	case <-time.After(time.Second):
		t.Fatal("scheduler did not stop")
	}
}
