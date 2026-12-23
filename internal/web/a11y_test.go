package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/joshknutson/TriageDeck/internal/config"
	"github.com/joshknutson/TriageDeck/internal/plugins"
	"github.com/joshknutson/TriageDeck/internal/plugins/github"
)

func TestHTMLAccessibilityStructure(t *testing.T) {
	reg := plugins.NewRegistry()
	reg.MustRegister(github.New())

	srv, err := NewServer(Dependencies{
		Config:   config.Default(),
		Registry: reg,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	pages := []struct {
		path   string
		checks []string
	}{
		{
			path: "/",
			checks: []string{
				`<html lang="en"`,
				`class="skip-link"`,
				`href="#main-content"`,
				`<main id="main-content"`,
				`<h1`,
				`aria-label="Queue filters"`,
				`aria-label="Search queue items"`,
				`role="status" aria-live="polite"`,
			},
		},
		{
			path: "/setup",
			checks: []string{
				`<html lang="en"`,
				`class="skip-link"`,
				`href="#main-content"`,
				`<main id="main-content"`,
				`<h1>`,
				`aria-label="Installed Plugins"`,
				`role="status" aria-live="polite"`,
			},
		},
		{
			path: "/plugins/github/logs",
			checks: []string{
				`<html lang="en"`,
				`class="skip-link"`,
				`href="#main-content"`,
				`<main id="main-content"`,
				`<h1>GitHub Logs</h1>`,
				`role="status" aria-live="polite"`,
				`aria-label="Log entries"`,
			},
		},
	}

	for _, tc := range pages {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", tc.path, rec.Code)
		}
		body := rec.Body.String()
		for _, want := range tc.checks {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s missing accessibility markup %q", tc.path, want)
			}
		}
	}
}
