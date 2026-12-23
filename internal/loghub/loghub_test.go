package loghub

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestRecordEvictsOldEntries(t *testing.T) {
	hub := New(2)
	for i := 1; i <= 3; i++ {
		hub.Record(Entry{PluginID: "github", Message: string(rune('0' + i))})
	}

	entries := hub.Entries("github")
	if len(entries) != 2 || entries[0].Message != "2" || entries[1].Message != "3" {
		t.Fatalf("per-plugin entries = %+v, want the two newest", entries)
	}
	global := hub.Entries("all")
	if len(global) != 3 {
		t.Fatalf("global entries = %d, want 3", len(global))
	}
}

func TestRecordEvictsGlobalEntries(t *testing.T) {
	hub := New(1)
	for i := 0; i < maxGlobalEntries+1; i++ {
		hub.Record(Entry{PluginID: string(rune(i + 1)), Message: "entry"})
	}
	entries := hub.Entries("all")
	if len(entries) != maxGlobalEntries {
		t.Fatalf("global entries = %d, want %d", len(entries), maxGlobalEntries)
	}
	if entries[0].ID != 2 || entries[len(entries)-1].ID != maxGlobalEntries+1 {
		t.Fatalf("global ring bounds = %d..%d", entries[0].ID, entries[len(entries)-1].ID)
	}
}

func TestEntriesFiltersByPlugin(t *testing.T) {
	hub := New(10)
	hub.Record(Entry{PluginID: "github", Message: "one"})
	hub.Record(Entry{PluginID: "forgejo", Message: "two"})
	hub.Record(Entry{PluginID: "github", Message: "three"})

	entries := hub.Entries("github")
	if len(entries) != 2 || entries[0].Message != "one" || entries[1].Message != "three" {
		t.Fatalf("github entries = %+v", entries)
	}
}

func TestSubscribeDeliversLiveEntriesAndUnsubscribes(t *testing.T) {
	hub := New(10)
	hub.Record(Entry{PluginID: "github", Message: "history"})
	history, ch, unsubscribe := hub.Subscribe("github")
	if len(history) != 1 || history[0].Message != "history" {
		t.Fatalf("subscription history = %+v", history)
	}
	hub.Record(Entry{PluginID: "github", Message: "live"})
	select {
	case entry := <-ch:
		if entry.Message != "live" {
			t.Fatalf("live entry = %+v", entry)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for live entry")
	}
	unsubscribe()
	unsubscribe()
	hub.Record(Entry{PluginID: "github", Message: "after unsubscribe"})
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("received an entry after unsubscribe")
		}
	case <-time.After(time.Second):
		t.Fatal("subscription channel was not closed")
	}
}

func TestClearRemovesPluginEntries(t *testing.T) {
	hub := New(10)
	hub.Record(Entry{PluginID: "github", Message: "one"})
	hub.Record(Entry{PluginID: "forgejo", Message: "two"})
	hub.Clear("github")

	if got := hub.Entries("github"); len(got) != 0 {
		t.Fatalf("github entries after clear = %+v", got)
	}
	if got := hub.Entries("all"); len(got) != 1 || got[0].PluginID != "forgejo" {
		t.Fatalf("global entries after clear = %+v", got)
	}
}

func TestMultiHandlerExtractsPluginIDFromRecordAndWithAttrs(t *testing.T) {
	hub := New(10)
	base := slog.NewTextHandler(io.Discard, nil)
	logger := slog.New(NewMultiHandler(base, hub))
	logger.Info("record attr", "plugin_id", "github", "count", 2)
	logger.With("plugin_id", "forgejo").Info("pre-attached attr")

	githubEntries := hub.Entries("github")
	forgejoEntries := hub.Entries("forgejo")
	if len(githubEntries) != 1 || githubEntries[0].Attrs["count"] != int64(2) {
		t.Fatalf("record-attr entries = %+v", githubEntries)
	}
	if len(forgejoEntries) != 1 || forgejoEntries[0].Message != "pre-attached attr" {
		t.Fatalf("pre-attached entries = %+v", forgejoEntries)
	}
}

func TestMultiHandlerSerializesErrorAttrAsString(t *testing.T) {
	hub := New(10)
	logger := slog.New(NewMultiHandler(slog.NewTextHandler(io.Discard, nil), hub))
	logger.Error("sync failed", "plugin_id", "microsoft365", "error", errors.New("boom 401"))
	entries := hub.Entries("microsoft365")
	if len(entries) != 1 {
		t.Fatalf("entries = %+v", entries)
	}
	raw, err := json.Marshal(entries[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"error":"boom 401"`) {
		t.Fatalf("serialized entry = %s; want string error", raw)
	}
}

func TestMultiHandlerForwardsToBase(t *testing.T) {
	var logged bool
	base := &captureHandler{logged: &logged}
	logger := slog.New(NewMultiHandler(base, New(10)))
	logger.Log(context.Background(), slog.LevelInfo, "forwarded")
	if !logged {
		t.Fatal("base handler did not receive the record")
	}
}

type captureHandler struct {
	logged *bool
}

func (h *captureHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *captureHandler) Handle(context.Context, slog.Record) error {
	*h.logged = true
	return nil
}
func (h *captureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *captureHandler) WithGroup(string) slog.Handler      { return h }
