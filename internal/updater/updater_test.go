package updater

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheckReleaseAndCache(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/repos/joshknutson/TriageDeck/releases/latest" {
			t.Errorf("unexpected request path %q", r.URL.Path)
		}
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("Accept = %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "TriageDeck/v1.0.0" {
			t.Errorf("User-Agent = %q", got)
		}
		_ = json.NewEncoder(w).Encode(releaseResponse{
			TagName: "v1.2.0",
			HTMLURL: "https://github.com/joshknutson/TriageDeck/releases/tag/v1.2.0",
			Name:    "Release 1.2.0",
		})
	}))
	defer server.Close()

	checker := New("v1.0.0")
	checker.APIBaseURL = server.URL
	checker.CacheTTL = time.Hour

	first, err := checker.Check(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !first.UpdateAvailable || first.LatestVersion != "v1.2.0" || first.ReleaseName != "Release 1.2.0" {
		t.Fatalf("unexpected release status: %+v", first)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests after first check = %d, want 1", got)
	}

	second, err := checker.Check(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if second.LatestVersion != first.LatestVersion || requests.Load() != 1 {
		t.Fatalf("successful result was not cached: status=%+v requests=%d", second, requests.Load())
	}
	if got := checker.Status(); got.CurrentVersion != "v1.0.0" || got.CheckedAt.IsZero() {
		t.Fatalf("Status returned incomplete snapshot: %+v", got)
	}

	if _, err := checker.Check(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests after forced check = %d, want 2", got)
	}
}

func TestCheckFallsBackToHighestTagOnNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/joshknutson/TriageDeck/releases/latest":
			http.NotFound(w, r)
		case "/repos/joshknutson/TriageDeck/tags":
			if got := r.URL.Query().Get("per_page"); got != "10" {
				t.Errorf("per_page = %q, want 10", got)
			}
			_ = json.NewEncoder(w).Encode([]tagResponse{
				{Name: "v0.9.9"},
				{Name: "v1.0.0-rc.1"},
				{Name: "v1.0.0"},
				{Name: "not-a-version"},
			})
		default:
			t.Errorf("unexpected request path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	checker := New("0.9.0")
	checker.APIBaseURL = server.URL
	status, err := checker.Check(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if status.LatestVersion != "v1.0.0" || !status.UpdateAvailable {
		t.Fatalf("unexpected fallback status: %+v", status)
	}
	if status.ReleaseURL != "https://github.com/joshknutson/TriageDeck/releases/tag/v1.0.0" {
		t.Fatalf("fallback release URL = %q", status.ReleaseURL)
	}
}

func TestCheckReportsHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	checker := New("dev")
	checker.APIBaseURL = server.URL
	status, err := checker.Check(context.Background(), false)
	if err == nil || status.Error == "" || status.CurrentVersion != "dev" {
		t.Fatalf("expected explicit error status, got status=%+v err=%v", status, err)
	}
	if got := checker.Status(); got.Error == "" || got.CurrentVersion != "dev" {
		t.Fatalf("Status lost error or current version: %+v", got)
	}
}

func TestIsNewer(t *testing.T) {
	tests := []struct {
		current string
		latest  string
		want    bool
	}{
		{"0.1.0", "0.1.1", true},
		{"v1.9.9", "v2.0.0", true},
		{"1.2.3-rc.1", "v1.2.4", true},
		{"1.2.3", "1.2.3-beta.1", false},
		{"dev", "1.0.0", false},
		{"1.2", "1.2.3", false},
		{"1.2.3", "1.2.3.4", false},
	}
	for _, test := range tests {
		t.Run(test.current+"-"+test.latest, func(t *testing.T) {
			if got := IsNewer(test.current, test.latest); got != test.want {
				t.Errorf("IsNewer(%q, %q) = %t, want %t", test.current, test.latest, got, test.want)
			}
		})
	}
}
