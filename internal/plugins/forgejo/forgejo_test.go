package forgejo

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

func TestAuthSpecAndConfiguration(t *testing.T) {
	p := New()
	spec := p.AuthSpec()
	if p.ID() != "forgejo" || p.DisplayName() != "Forgejo" || p.Icon() != "FJ" || p.AccentColor() != "#FB923C" {
		t.Fatal("unexpected Forgejo plugin metadata")
	}
	if p.Description() != "Self-hosted Forgejo / Gitea pull requests awaiting review and assigned issues." {
		t.Fatalf("Description = %q", p.Description())
	}
	if spec.ProviderName != "Forgejo" ||
		spec.Summary != "Create a read-only personal access token on your Forgejo or Gitea instance (replace codeberg.org with your instance URL)." ||
		spec.TokenURL != "https://codeberg.org/user/settings/applications" ||
		spec.TokenURLLabel != "Open Forgejo Token Settings (example)" || spec.EnvKey != "FORGEJO_TOKEN" || spec.TokenPlaceholder != "fjo_..." {
		t.Fatalf("unexpected AuthSpec: %+v", spec)
	}
	if len(spec.Scopes) != 3 || spec.Scopes[0] != "read:issue" || spec.Scopes[1] != "read:repository" || spec.Scopes[2] != "read:user" ||
		len(spec.Steps) < 4 || len(spec.AdditionalFields) != 2 ||
		spec.AdditionalFields[0].EnvKey != "FORGEJO_BASE_URL" || spec.AdditionalFields[0].Placeholder != "https://codeberg.org" || !spec.AdditionalFields[0].Required ||
		spec.AdditionalFields[1].EnvKey != "FORGEJO_USERNAME" || spec.AdditionalFields[1].Placeholder != "auto-discovered via /api/v1/user" || spec.AdditionalFields[1].Required {
		t.Fatalf("unexpected AuthSpec scopes, steps, or fields: %+v", spec)
	}
	if p.IsConfigured(nil) || p.IsConfigured(func(string) string { return " " }) {
		t.Fatal("plugin configured without required credentials")
	}
	if !p.IsConfigured(func(key string) string {
		if key == "FORGEJO_TOKEN" {
			return "token"
		}
		if key == "FORGEJO_BASE_URL" {
			return "https://codeberg.org"
		}
		return ""
	}) {
		t.Fatal("plugin should be configured with token and base URL")
	}
}

func TestFastAndFullSync(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token test-token" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/api/v1/user":
			fmt.Fprint(w, `{"login":"triager"}`)
		case "/api/v1/repos/issues/search":
			query := r.URL.Query()
			calls = append(calls, query.Get("type"))
			if query.Get("state") != "open" {
				t.Errorf("state = %q", query.Get("state"))
			}
			switch query.Get("type") {
			case "pulls":
				if query.Get("review_requested") == "true" {
					fmt.Fprint(w, `[
						{"id":101,"number":12,"title":"Fix auth","body":"Review this","state":"open","html_url":"https://git.example.com/acme/app/pulls/12","created_at":"2026-12-20T10:00:00Z","updated_at":"2026-12-21T10:00:00Z","user":{"login":"dev-a"},"repository":{"full_name":"acme/app"},"labels":[{"name":"security"}]},
						{"id":102,"number":13,"title":"Tune cache","body":"","state":"open","html_url":"https://git.example.com/acme/app/pulls/13","created_at":"2026-12-20T11:00:00Z","updated_at":"2026-12-21T11:00:00Z","user":{"login":"dev-b"},"repository":{"full_name":"acme/app"},"labels":[{"name":"performance"}]}
					]`)
				} else {
					fmt.Fprint(w, `[
						{"id":101,"number":12,"title":"Fix auth","body":"Review this","state":"open","html_url":"https://git.example.com/acme/app/pulls/12","created_at":"2026-12-20T10:00:00Z","updated_at":"2026-12-21T10:00:00Z","user":{"login":"dev-a"},"repository":{"full_name":"acme/app"},"labels":[{"name":"security"}]}
					]`)
				}
			case "issues":
				if query.Get("assigned") == "true" {
					fmt.Fprint(w, `[
						{"id":101,"number":12,"title":"Duplicate PR result","state":"open","html_url":"https://git.example.com/acme/app/pulls/12","repository":{"full_name":"acme/app"},"labels":[]},
						{"id":201,"number":22,"title":"Assigned bug","body":"Reproduce","state":"open","html_url":"https://git.example.com/acme/app/issues/22","created_at":"2026-12-19T10:00:00Z","updated_at":"2026-12-21T12:00:00Z","user":{"login":"dev-c"},"repository":{"full_name":"acme/app"},"labels":[{"name":"p0"}]}
					]`)
				} else {
					fmt.Fprint(w, `[]`)
				}
			default:
				t.Errorf("unexpected query %v", query)
				http.Error(w, "unexpected query", http.StatusBadRequest)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	// Leave p.BaseURL empty to prove Sync uses FORGEJO_BASE_URL from getenv.
	p := New()
	getenv := func(key string) string {
		switch key {
		case "FORGEJO_TOKEN":
			return "test-token"
		case "FORGEJO_BASE_URL":
			return server.URL
		default:
			return ""
		}
	}

	fast, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if len(fast.Items) != 2 || fast.PruneMissing {
		t.Fatalf("fast result = %d items, prune=%v", len(fast.Items), fast.PruneMissing)
	}
	if fast.Items[0].Priority != plugins.PriorityCritical || fast.Items[1].Priority != plugins.PriorityHigh {
		t.Errorf("fast priorities = %q, %q", fast.Items[0].Priority, fast.Items[1].Priority)
	}
	if fast.Items[0].Author != "dev-a" || fast.Items[0].Metadata["repository"] != "acme/app" || !strings.Contains(fast.Message, "@triager") {
		t.Errorf("incomplete PR mapping or username discovery: %+v", fast.Items[0])
	}
	if len(calls) != 2 || calls[0] != "pulls" || calls[1] != "pulls" {
		t.Fatalf("fast calls = %#v", calls)
	}

	calls = nil
	full, err := p.Sync(context.Background(), plugins.SyncModeFull, plugins.PluginConfig{}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Items) != 3 || !full.PruneMissing {
		t.Fatalf("full result = %d items, prune=%v", len(full.Items), full.PruneMissing)
	}
	if full.Items[2].Kind != "issue" || full.Items[2].Priority != plugins.PriorityCritical {
		t.Errorf("assigned issue mapping = %+v", full.Items[2])
	}
	if len(calls) != 4 || calls[0] != "pulls" || calls[1] != "pulls" || calls[2] != "issues" || calls[3] != "issues" {
		t.Fatalf("full calls = %#v", calls)
	}
}

func TestSyncErrors(t *testing.T) {
	_, err := New().Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, nil)
	if err == nil || !strings.Contains(err.Error(), "FORGEJO_TOKEN") {
		t.Fatalf("expected configuration error, got %v", err)
	}

	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "denied", status)
		}))
		p := New()
		p.BaseURL = server.URL
		_, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, func(key string) string {
			if key == "FORGEJO_TOKEN" {
				return "secret"
			}
			if key == "FORGEJO_BASE_URL" {
				return server.URL
			}
			return ""
		})
		server.Close()
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(http.StatusText(status))) && !strings.Contains(err.Error(), fmt.Sprint(status)) {
			t.Errorf("status %d error = %v", status, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Error("error leaked token")
		}
	}
}
