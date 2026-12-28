package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/joshknutson/TriageDeck/internal/brief"
	"github.com/joshknutson/TriageDeck/internal/clidetect"
	"github.com/joshknutson/TriageDeck/internal/config"
	"github.com/joshknutson/TriageDeck/internal/plugins"
	"github.com/joshknutson/TriageDeck/internal/store"
)

type stubBriefRunner struct {
	response string
}

func (s stubBriefRunner) Run(_ context.Context, _, _ string) (string, error) {
	return s.response, nil
}

func TestBriefEndpoints(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	env, err := config.NewEnvStore(filepath.Join(t.TempDir(), ".env"))
	if err != nil {
		t.Fatalf("open env store: %v", err)
	}
	if _, err := st.UpsertItems(context.Background(), "salesforce", []plugins.Item{
		{
			ID:              "salesforce:101",
			PluginID:        "salesforce",
			ExternalID:      "101",
			Title:           "Urgent Client down",
			Priority:        plugins.PriorityCritical,
			Status:          "open",
			SourceUpdatedAt: time.Now().UTC(),
		},
	}, false); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	detect := func() clidetect.DetectedCLIs { return clidetect.DetectedCLIs{OpenCode: true} }
	briefSvc := brief.NewService(st, env, detect, stubBriefRunner{
		response: `{"summary":"Client down right now.","urgent":[{"id":"salesforce:101","reason":"Critical outage"}],"easy_wins":[],"slipping":[]}`,
	}, nil)

	srv, err := NewServer(Dependencies{
		Config:         config.Default(),
		Env:            env,
		Store:          st,
		Brief:          briefSvc,
		Registry:       plugins.NewRegistry(),
		DetectCLIsFunc: detect,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// Save settings
	settingsBody, _ := json.Marshal(brief.Config{
		Enabled:         true,
		Provider:        "auto",
		AutoInterval:    "30m",
		OnlyIfChanged:   true,
		UrgentInterrupt: true,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/brief/settings", bytes.NewReader(settingsBody))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings status = %d body = %s", rec.Code, rec.Body.String())
	}

	// Generate
	req = httptest.NewRequest(http.MethodPost, "/api/brief/generate", bytes.NewReader([]byte(`{"force":true}`)))
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("generate status = %d body = %s", rec.Code, rec.Body.String())
	}
	var genResp struct {
		AIBrief brief.StatusView `json:"ai_brief"`
		Brief   brief.Brief      `json:"brief"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &genResp); err != nil {
		t.Fatalf("decode generate response: %v", err)
	}
	if !genResp.AIBrief.HasBrief || genResp.Brief.Provider != "opencode" || len(genResp.Brief.Urgent) != 1 {
		t.Fatalf("unexpected generate response: %+v", genResp)
	}

	// GET /api/brief
	req = httptest.NewRequest(http.MethodGet, "/api/brief", nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d body = %s", rec.Code, rec.Body.String())
	}

	// POST /api/brief/ack
	req = httptest.NewRequest(http.MethodPost, "/api/brief/ack", nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("ack status = %d body = %s", rec.Code, rec.Body.String())
	}
}
