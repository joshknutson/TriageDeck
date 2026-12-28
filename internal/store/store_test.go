package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return st
}

func testItem(externalID, title string, priority plugins.Priority, updated time.Time) plugins.Item {
	return plugins.Item{
		PluginID:        "github",
		ExternalID:      externalID,
		ID:              plugins.MakeItemID("github", externalID),
		Title:           title,
		Summary:         "summary " + title,
		Author:          "author",
		Priority:        priority,
		Status:          "open",
		Labels:          []string{"test"},
		SourceUpdatedAt: updated,
		FirstSeenAt:     updated.Add(-time.Hour),
		LastSyncedAt:    updated,
		Metadata:        map[string]string{"source": "test"},
	}
}

func TestOpenAppliesMigrationsIdempotently(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	var migrationCount int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&migrationCount); err != nil {
		t.Fatal(err)
	}
	if migrationCount != 3 {
		t.Fatalf("migration count = %d, want 3", migrationCount)
	}
	var tableCount int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('items', 'plugin_sync_state', 'dispatch_events', 'personal_todos', 'ai_briefs')`).Scan(&tableCount); err != nil {
		t.Fatal(err)
	}
	if tableCount != 5 {
		t.Fatalf("application table count = %d, want 5", tableCount)
	}
	var todoIndexCount int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_personal_todos_order'`).Scan(&todoIndexCount); err != nil {
		t.Fatal(err)
	}
	if todoIndexCount != 1 {
		t.Fatalf("personal todo index count = %d, want 1", todoIndexCount)
	}
	if err := st.migrate(ctx); err != nil {
		t.Fatalf("rerun migration: %v", err)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&migrationCount); err != nil {
		t.Fatal(err)
	}
	if migrationCount != 3 {
		t.Fatalf("migration count after rerun = %d, want 3", migrationCount)
	}
}

func TestPersonalTodosCRUDAndOrdering(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	if _, err := st.CreateTodo(ctx, " \t ", plugins.PriorityHigh); err == nil {
		t.Fatal("CreateTodo accepted an empty title")
	}
	first, err := st.CreateTodo(ctx, "  First task  ", "")
	if err != nil {
		t.Fatal(err)
	}
	if first.Title != "First task" || first.Priority != plugins.PriorityMedium || first.Completed {
		t.Fatalf("created todo = %+v", first)
	}
	second, err := st.CreateTodo(ctx, "Second task", plugins.Priority("HIGH"))
	if err != nil {
		t.Fatal(err)
	}
	if second.Priority != plugins.PriorityHigh || second.ID == first.ID {
		t.Fatalf("created todo priority/ID = %+v", second)
	}
	third, err := st.CreateTodo(ctx, "Third task", plugins.PriorityLow)
	if err != nil {
		t.Fatal(err)
	}

	// Fix timestamps so ordering doesn't depend on clock resolution.
	if _, err := st.db.ExecContext(ctx, `UPDATE personal_todos SET created_at = CASE id
		WHEN ? THEN ? WHEN ? THEN ? WHEN ? THEN ? END`,
		first.ID, formatTime(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
		second.ID, formatTime(time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)),
		third.ID, formatTime(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))); err != nil {
		t.Fatal(err)
	}
	toggled, err := st.ToggleTodo(ctx, second.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if !toggled.Completed || toggled.Title != second.Title || toggled.Priority != second.Priority {
		t.Fatalf("toggled todo = %+v", toggled)
	}

	todos, err := st.ListTodos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(todos) != 3 || todos[0].ID != third.ID || todos[1].ID != first.ID || todos[2].ID != second.ID {
		t.Fatalf("todo order = %v, want incomplete newest-first then completed", todoIDs(todos))
	}

	if err := st.DeleteTodo(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteTodo(ctx, first.ID); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("second DeleteTodo error = %v, want not found", err)
	}
	if _, err := st.ToggleTodo(ctx, "missing", true); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("ToggleTodo error = %v, want not found", err)
	}
	if todos, err := st.ListTodos(ctx); err != nil || len(todos) != 2 {
		t.Fatalf("ListTodos after delete = %v, %v; want 2 todos", todoIDs(todos), err)
	}
}

func TestListTodosReturnsNonNilEmptySlice(t *testing.T) {
	todos, err := newTestStore(t).ListTodos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if todos == nil || len(todos) != 0 {
		t.Fatalf("empty todos = %#v, want non-nil empty slice", todos)
	}
}

func TestUpsertPreservesUserTriageFields(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	firstSeen := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	item := testItem("one", "before", plugins.PriorityLow, firstSeen.Add(time.Hour))
	item.FirstSeenAt = firstSeen
	if _, err := st.UpsertItems(ctx, "github", []plugins.Item{item}, false); err != nil {
		t.Fatal(err)
	}
	snoozedUntil := time.Now().UTC().Add(time.Hour)
	if err := st.UpdateTriageState(ctx, item.ID, plugins.StateSnoozed, &snoozedUntil); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordDispatch(ctx, item.ID, "github", "dispatch-1", "review", "queued", "sent", time.Now()); err != nil {
		t.Fatal(err)
	}
	updated := testItem("one", "after", plugins.PriorityCritical, firstSeen.Add(2*time.Hour))
	updated.FirstSeenAt = firstSeen.Add(-24 * time.Hour)
	updated.DispatchSummary = "plugin must not overwrite this"
	if _, err := st.UpsertItems(ctx, "github", []plugins.Item{updated}, false); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "after" || got.Priority != plugins.PriorityCritical {
		t.Fatalf("source fields were not updated: %+v", got)
	}
	if got.TriageState != plugins.StateDispatched {
		t.Fatalf("triage state = %q, want dispatched", got.TriageState)
	}
	if got.SnoozedUntil == nil || !got.SnoozedUntil.Equal(snoozedUntil) {
		t.Fatalf("snooze was not preserved: %v", got.SnoozedUntil)
	}
	if !got.FirstSeenAt.Equal(firstSeen) {
		t.Fatalf("first seen = %s, want %s", got.FirstSeenAt, firstSeen)
	}
	if got.DispatchSummary != "sent" {
		t.Fatalf("dispatch summary = %q, want preserved value", got.DispatchSummary)
	}
}

func TestFullSyncPrunesMissingItemsOnlyForPlugin(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	items := []plugins.Item{testItem("keep", "keep", plugins.PriorityMedium, now), testItem("remove", "remove", plugins.PriorityLow, now)}
	other := testItem("other", "other", plugins.PriorityMedium, now)
	other.PluginID = "ado"
	other.ID = plugins.MakeItemID("ado", other.ExternalID)
	if _, err := st.UpsertItems(ctx, "github", items, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertItems(ctx, "ado", []plugins.Item{other}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertItems(ctx, "github", items[:1], true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetItem(ctx, items[1].ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("removed item lookup error = %v, want no rows", err)
	}
	if _, err := st.GetItem(ctx, other.ID); err != nil {
		t.Fatalf("item from another plugin was pruned: %v", err)
	}
	if _, err := st.UpsertItems(ctx, "github", nil, true); err != nil {
		t.Fatal(err)
	}
	if count, err := st.CountItems(ctx); err != nil || count != 1 {
		t.Fatalf("count after empty prune = %d, %v; want 1", count, err)
	}
}

func TestListItemsWakesExpiredSnoozes(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	item := testItem("sleeping", "sleeping", plugins.PriorityMedium, now)
	if _, err := st.UpsertItems(ctx, "github", []plugins.Item{item}, false); err != nil {
		t.Fatal(err)
	}
	expired := now.Add(-time.Minute)
	if err := st.UpdateTriageState(ctx, item.ID, plugins.StateSnoozed, &expired); err != nil {
		t.Fatal(err)
	}
	items, err := st.ListItems(ctx, ItemFilter{States: []plugins.TriageState{plugins.StateActive}})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].TriageState != plugins.StateActive || items[0].SnoozedUntil != nil {
		t.Fatalf("expired snooze was not awakened: %+v", items)
	}
}

func TestListItemsFiltersAndSorts(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	low := testItem("a", "Needle low", plugins.PriorityLow, now)
	high := testItem("b", "Needle high", plugins.PriorityHigh, now.Add(-time.Hour))
	critical := testItem("c", "Other", plugins.PriorityCritical, now.Add(-2*time.Hour))
	earlyDue, lateDue := now.Add(time.Hour), now.Add(2*time.Hour)
	low.DueAt = &lateDue
	high.DueAt = &earlyDue
	critical.PluginID = "ado"
	critical.ID = plugins.MakeItemID("ado", critical.ExternalID)
	if _, err := st.UpsertItems(ctx, "github", []plugins.Item{low, high}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertItems(ctx, "ado", []plugins.Item{critical}, false); err != nil {
		t.Fatal(err)
	}

	items, err := st.ListItems(ctx, ItemFilter{PluginID: "github", Query: "Needle", SortBy: "priority"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ExternalID != "b" {
		t.Fatalf("priority sort/filter got %v", itemIDs(items))
	}
	items, err = st.ListItems(ctx, ItemFilter{Priority: plugins.PriorityCritical, SortBy: "updated"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ExternalID != "c" {
		t.Fatalf("priority filter got %v", itemIDs(items))
	}
	items, err = st.ListItems(ctx, ItemFilter{SortBy: "due"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[0].ExternalID != "b" || items[1].ExternalID != "a" {
		t.Fatalf("due sort got %v", itemIDs(items))
	}
}

func TestRecordDispatchLogsAndUpdatesItem(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	item := testItem("dispatch", "dispatch", plugins.PriorityHigh, time.Now().UTC())
	if _, err := st.UpsertItems(ctx, "github", []plugins.Item{item}, false); err != nil {
		t.Fatal(err)
	}
	when := time.Now().UTC().Truncate(time.Second)
	if err := st.RecordDispatch(ctx, item.ID, "github", "dispatch-42", "review", "queued", "queued summary", when); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TriageState != plugins.StateDispatched || got.DispatchSummary != "queued summary" {
		t.Fatalf("dispatch did not update item: %+v", got)
	}
	var eventCount int
	var created string
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*), created_at FROM dispatch_events WHERE id = ?`, "dispatch-42").Scan(&eventCount, &created); err != nil {
		t.Fatal(err)
	}
	if eventCount != 1 {
		t.Fatalf("event count = %d, want 1", eventCount)
	}
	parsed, err := parseTime(created)
	if err != nil || !parsed.Equal(when) {
		t.Fatalf("event timestamp = %q (%v), want %s", created, err, when)
	}
}

func TestRecordSyncResultPreservesOtherCadence(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	if err := st.RecordSyncResult(ctx, "github", plugins.SyncModeFast, 3, "fast ok", nil); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordSyncResult(ctx, "github", plugins.SyncModeFull, 5, "full failed", errors.New("network down")); err != nil {
		t.Fatal(err)
	}
	states, err := st.GetSyncStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state := states["github"]
	if state.LastFastSync == nil || state.LastFullSync == nil {
		t.Fatalf("cadence timestamps missing: %+v", state)
	}
	if state.LastError != "network down" || state.LastMessage != "full failed" || state.ItemCount != 5 {
		t.Fatalf("latest sync state = %+v", state)
	}
}

func itemIDs(items []plugins.Item) []string {
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ExternalID
	}
	return ids
}

func todoIDs(todos []PersonalTodo) []string {
	ids := make([]string, len(todos))
	for i := range todos {
		ids[i] = todos[i].ID
	}
	return ids
}
