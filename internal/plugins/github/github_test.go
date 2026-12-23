package github

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

func TestAuthSpecAndConfiguration(t *testing.T) {
	p := New()
	spec := p.AuthSpec()
	if !strings.Contains(spec.TokenURL, "name=triageDeck_"+time.Now().Format("0106")) || spec.TokenURLLabel != "Create GitHub Fine-Grained Token" || spec.EnvKey != "GITHUB_TOKEN" {
		t.Fatalf("unexpected AuthSpec: %+v", spec)
	}
	if len(spec.Scopes) != 3 || len(spec.AdditionalFields) != 2 ||
		spec.AdditionalFields[0].EnvKey != "GITHUB_USERNAME" || spec.AdditionalFields[0].Required ||
		spec.AdditionalFields[1].EnvKey != "GITHUB_REPOS" || spec.AdditionalFields[1].Required {
		t.Fatalf("unexpected AuthSpec permissions or fields: %+v", spec)
	}
	if got := buildGitHubScopeQualifier("ImageTrendDev/patient-registry, https://github.com/ImageTrendDev/shared-ui, ImageTrendDev"); got != "repo:ImageTrendDev/patient-registry repo:ImageTrendDev/shared-ui org:ImageTrendDev" {
		t.Fatalf("buildGitHubScopeQualifier = %q", got)
	}
	if p.IsConfigured(nil) || p.IsConfigured(func(string) string { return " \t" }) {
		t.Fatal("plugin configured without a token")
	}
	if !p.IsConfigured(func(key string) string {
		if key == "GITHUB_TOKEN" {
			return "token"
		}
		return ""
	}) {
		t.Fatal("plugin should be configured with a token")
	}
	if !p.IsConfigured(func(key string) string {
		return map[string]string{"GITHUB_AUTH_MODE": "GH_CLI"}[key]
	}) {
		t.Fatal("plugin should be configured with GitHub CLI SSO")
	}
}

func TestGitHubCLISyncUsesToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer gh-cli-token" {
			t.Errorf("Authorization = %q, want GitHub CLI token", got)
		}
		fmt.Fprint(w, `{"items":[]}`)
	}))
	defer server.Close()
	p := New()
	p.BaseURL, p.HTTPClient = server.URL, server.Client()
	p.GHTokenFunc = func(context.Context) (string, error) { return "gh-cli-token", nil }
	result, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{
		Settings: map[string]any{
			"include_review_requests": true,
			"include_authored_prs":    false,
			"include_owned_prs":       false,
		},
	}, func(key string) string {
		switch key {
		case "GITHUB_AUTH_MODE":
			return "gh_cli"
		case "GITHUB_USERNAME":
			return "triager"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 0 {
		t.Fatalf("items = %+v", result.Items)
	}
}

func TestFastAndFullSync(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		if r.URL.Path == "/notifications" {
			fmt.Fprint(w, `[
				{"id":"9001","reason":"security_alert","unread":true,"updated_at":"2026-12-21T14:00:00Z","subject":{"title":"Dependabot alert: upgrade golang.org/x/net","url":"","type":"RepositoryVulnerabilityAlert"},"repository":{"full_name":"triager/app","html_url":"https://github.com/triager/app"}}
			]`)
			return
		}
		if r.URL.Path != "/search/issues" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		q := r.URL.Query().Get("q")
		queries = append(queries, q)
		switch q {
		case "is:pr is:open review-requested:triager":
			fmt.Fprint(w, `{"items":[
				{"id":101,"number":12,"title":"Fix auth","body":"Review this","state":"open","html_url":"https://github.com/acme/app/pull/12","repository_url":"https://api.github.com/repos/acme/app","created_at":"2026-12-20T10:00:00Z","updated_at":"2026-12-21T10:00:00Z","user":{"login":"dev-a"},"labels":[{"name":"security"}],"pull_request":{"url":"https://api.github.com/repos/acme/app/pulls/12"}},
				{"id":102,"number":13,"title":"Tune cache","body":"","state":"open","html_url":"https://github.com/acme/app/pull/13","repository_url":"https://api.github.com/repos/acme/app","created_at":"2026-12-20T11:00:00Z","updated_at":"2026-12-21T11:00:00Z","user":{"login":"dev-b"},"labels":[{"name":"performance"}],"pull_request":{"url":"https://api.github.com/repos/acme/app/pulls/13"}}
			]}`)
		case "is:pr is:open author:triager":
			fmt.Fprint(w, `{"items":[]}`)
		case "is:pr is:open user:triager":
			fmt.Fprint(w, `{"items":[
				{"id":103,"number":14,"title":"Bump deps (security)","body":"Dependabot bump","state":"open","html_url":"https://github.com/triager/app/pull/14","repository_url":"https://api.github.com/repos/triager/app","created_at":"2026-12-21T08:00:00Z","updated_at":"2026-12-21T09:00:00Z","user":{"login":"dependabot[bot]"},"labels":[{"name":"dependencies"}],"pull_request":{"url":"https://api.github.com/repos/triager/app/pulls/14"}}
			]}`)
		case "is:issue is:open assignee:triager":
			fmt.Fprint(w, `{"items":[{"id":201,"number":22,"title":"Assigned bug","body":"Reproduce","state":"open","html_url":"https://github.com/acme/app/issues/22","repository_url":"https://api.github.com/repos/acme/app","created_at":"2026-12-19T10:00:00Z","updated_at":"2026-12-21T12:00:00Z","user":{"login":"dev-c"},"labels":[{"name":"p0"}]}]}`)
		case "is:issue is:open user:triager":
			fmt.Fprint(w, `{"items":[]}`)
		default:
			t.Errorf("unexpected search query %q", q)
			http.Error(w, "unexpected query", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	p := New()
	p.BaseURL = server.URL
	getenv := func(key string) string {
		switch key {
		case "GITHUB_TOKEN":
			return "test-token"
		case "GITHUB_USERNAME":
			return "triager"
		}
		return ""
	}

	fast, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if len(fast.Items) != 3 || fast.PruneMissing {
		t.Fatalf("fast result = %d items, prune=%v", len(fast.Items), fast.PruneMissing)
	}
	if fast.Items[0].Priority != plugins.PriorityCritical || fast.Items[1].Priority != plugins.PriorityHigh {
		t.Errorf("fast priorities = %q, %q", fast.Items[0].Priority, fast.Items[1].Priority)
	}
	if fast.Items[2].Kind != "dependabot_pr" || fast.Items[2].Priority != plugins.PriorityHigh {
		t.Errorf("dependabot PR mapping = %+v", fast.Items[2])
	}
	if fast.Items[0].Author != "dev-a" || fast.Items[0].Metadata["repository"] != "acme/app" {
		t.Errorf("incomplete PR mapping: %+v", fast.Items[0])
	}
	if len(queries) != 3 || queries[0] != "is:pr is:open review-requested:triager" || queries[1] != "is:pr is:open author:triager" || queries[2] != "is:pr is:open user:triager" {
		t.Fatalf("fast queries = %#v", queries)
	}

	queries = nil
	full, err := p.Sync(context.Background(), plugins.SyncModeFull, plugins.PluginConfig{}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Items) != 5 || !full.PruneMissing {
		t.Fatalf("full result = %d items, prune=%v", len(full.Items), full.PruneMissing)
	}
	if full.Items[3].Kind != "issue" || full.Items[3].Priority != plugins.PriorityCritical {
		t.Errorf("assigned issue mapping = %+v", full.Items[3])
	}
	if full.Items[4].Kind != "notification" || full.Items[4].Priority != plugins.PriorityCritical || !strings.HasSuffix(full.Items[4].URL, "/security/dependabot") {
		t.Errorf("notification mapping = %+v", full.Items[4])
	}
}

func TestUsernameAutoDiscoveryAndRateLimitError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user":
			if r.Header.Get("Authorization") != "Bearer secret" {
				t.Errorf("missing bearer token on /user")
			}
			fmt.Fprint(w, `{"login":"discovered"}`)
		case "/search/issues":
			if r.URL.Query().Get("q") != "is:pr is:open review-requested:discovered" {
				t.Errorf("query did not use discovered user: %q", r.URL.Query().Get("q"))
			}
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1790000000")
			http.Error(w, `{"message":"API rate limit exceeded"}`, http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := New()
	p.BaseURL = server.URL
	_, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, func(key string) string {
		if key == "GITHUB_TOKEN" {
			return "secret"
		}
		return ""
	})
	if err == nil || !strings.Contains(err.Error(), "rate limit exceeded") {
		t.Fatalf("expected actionable rate limit error, got %v", err)
	}
	if strings.Contains(err.Error(), "secret") {
		t.Fatal("error leaked token")
	}
}

func TestSyncRequiresToken(t *testing.T) {
	_, err := New().Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
		t.Fatalf("expected missing-token error, got %v", err)
	}
}

func TestOrgScopedTokenSkipsUnavailableSearches(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/notifications" {
			fmt.Fprint(w, `[]`)
			return
		}
		if r.URL.Path != "/search/issues" {
			t.Errorf("unexpected path %q", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		switch q := r.URL.Query().Get("q"); q {
		case "is:pr is:open review-requested:triager":
			fmt.Fprint(w, `{"items":[{"id":301,"number":31,"title":"Review this PR","state":"open","html_url":"https://github.com/acme/app/pull/31","repository_url":"https://api.github.com/repos/acme/app","created_at":"2026-12-20T10:00:00Z","updated_at":"2026-12-21T10:00:00Z","user":{"login":"dev-a"},"pull_request":{"url":"https://api.github.com/repos/acme/app/pulls/31"}}]}`)
		case "is:pr is:open author:triager":
			fmt.Fprint(w, `{"items":[{"id":302,"number":32,"title":"Authored PR","state":"open","html_url":"https://github.com/acme/app/pull/32","repository_url":"https://api.github.com/repos/acme/app","created_at":"2026-12-20T11:00:00Z","updated_at":"2026-12-21T11:00:00Z","user":{"login":"triager"},"pull_request":{"url":"https://api.github.com/repos/acme/app/pulls/32"}}]}`)
		case "is:pr is:open user:triager", "is:issue is:open user:triager":
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"message":"Validation Failed","errors":[{"message":"The listed users and repositories cannot be searched either because the resources do not exist or you do not have permission to view them.","resource":"Search","field":"q","code":"invalid"}]}`)
		case "is:issue is:open assignee:triager":
			http.Error(w, `{"message":"Resource not accessible by integration"}`, http.StatusForbidden)
		default:
			t.Errorf("unexpected search query %q", q)
			http.Error(w, "unexpected query", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	p := New()
	p.BaseURL = server.URL
	cfg := plugins.PluginConfig{Settings: map[string]any{"include_notifications": false}}
	result, err := p.Sync(context.Background(), plugins.SyncModeFull, cfg, func(key string) string {
		switch key {
		case "GITHUB_TOKEN":
			return "org-scoped-token"
		case "GITHUB_USERNAME":
			return "triager"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("Sync returned error: %v", err)
	}
	if len(result.Items) != 2 || !result.PruneMissing {
		t.Fatalf("result = %d items, prune=%v", len(result.Items), result.PruneMissing)
	}
	if result.Items[0].Kind != "pr_review" || result.Items[1].Kind != "pr" {
		t.Errorf("returned item kinds = %q, %q", result.Items[0].Kind, result.Items[1].Kind)
	}
	for _, note := range []string{
		"personal repo PRs skipped (token lacks access)",
		"assigned issues skipped (token lacks issues permission)",
		"personal repo issues skipped (token lacks access)",
	} {
		if !strings.Contains(result.Message, note) {
			t.Errorf("result message %q does not include %q", result.Message, note)
		}
	}
}

func TestSyncReturnsAuthenticationFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
	}))
	defer server.Close()
	p := New()
	p.BaseURL = server.URL
	_, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, func(key string) string {
		if key == "GITHUB_TOKEN" {
			return "invalid-token"
		}
		if key == "GITHUB_USERNAME" {
			return "triager"
		}
		return ""
	})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected authentication error, got %v", err)
	}
}
