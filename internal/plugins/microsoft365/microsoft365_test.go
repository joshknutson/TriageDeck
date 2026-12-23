package microsoft365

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
	if p.ID() != "microsoft365" || p.DisplayName() != "Microsoft 365" || p.Icon() != "M365" || p.AccentColor() != "#D83B01" {
		t.Fatal("unexpected Microsoft 365 plugin metadata")
	}
	if spec.ProviderName != "Microsoft 365" ||
		spec.TokenURL != "https://developer.microsoft.com/en-us/graph/graph-explorer" ||
		spec.TokenURLLabel != "Open Microsoft Graph Explorer" ||
		spec.EnvKey != "M365_ACCESS_TOKEN" || !strings.Contains(spec.Summary, "flaggedEmails") ||
		!strings.Contains(spec.Summary, "does not require Teams admin consent") {
		t.Fatalf("unexpected AuthSpec: %+v", spec)
	}
	wantScopes := []string{
		"Tasks.Read (To Do, Flagged Emails, Planner)",
		"User.Read",
		"Chat.Read (optional, Phase 2 Teams mentions)",
	}
	if len(spec.Scopes) != len(wantScopes) {
		t.Fatalf("Scopes = %v; want %v", spec.Scopes, wantScopes)
	}
	for i := range wantScopes {
		if spec.Scopes[i] != wantScopes[i] {
			t.Errorf("Scopes[%d] = %q; want %q", i, spec.Scopes[i], wantScopes[i])
		}
	}
	if len(spec.ExtraLinks) != 1 || spec.ExtraLinks[0] != (plugins.AuthLink{
		Label: "Azure Portal App Registrations",
		URL:   "https://portal.azure.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade",
	}) {
		t.Fatalf("unexpected AuthSpec links: %+v", spec.ExtraLinks)
	}
	if len(spec.AdditionalFields) != 2 ||
		spec.AdditionalFields[0].EnvKey != "M365_TENANT_ID" || spec.AdditionalFields[0].Required ||
		spec.AdditionalFields[1].EnvKey != "M365_CLIENT_ID" || spec.AdditionalFields[1].Required {
		t.Fatalf("unexpected additional AuthSpec fields: %+v", spec.AdditionalFields)
	}

	if p.IsConfigured(nil) || p.IsConfigured(func(string) string { return " \t" }) {
		t.Fatal("plugin configured without an access token")
	}
	if !p.IsConfigured(func(key string) string {
		if key == "M365_ACCESS_TOKEN" {
			return "token"
		}
		return ""
	}) {
		t.Fatal("plugin should be configured with an access token")
	}
}

func TestSyncFastAndFull(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("Accept") != "application/json" {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		switch {
		case r.URL.Path == "/v1.0/me/todo/lists":
			fmt.Fprint(w, `{"value":[{"id":"work","displayName":"Work","wellknownListName":""},{"id":"flagged","displayName":"Flagged email","wellknownListName":"flaggedEmails"}]}`)
		case r.URL.Path == "/v1.0/me/todo/lists/work/tasks":
			if r.URL.Query().Get("$filter") != "status ne 'completed'" {
				t.Errorf("unexpected To Do filter: %q", r.URL.RawQuery)
			}
			fmt.Fprintf(w, `{"value":[
				{"id":"todo-low","title":"Routine","status":"notStarted","importance":"low","body":{"content":"ordinary"},"createdDateTime":"2026-01-02T03:04:05Z"},
				{"id":"todo-high","title":"High task","status":"inProgress","importance":"high","dueDateTime":{"dateTime":%q,"timeZone":"UTC"}},
				{"id":"todo-urgent","title":"P1 release","status":"notStarted","importance":"low"},
				{"id":"todo-overdue","title":"Past due","status":"notStarted","importance":"medium","dueDateTime":{"dateTime":%q}},
				{"id":"todo-due","title":"Due soon","status":"notStarted","importance":"medium","dueDateTime":{"dateTime":%q}},
				{"id":"todo-complete","title":"Done","status":"completed","importance":"high"}
			]}`,
				time.Now().Add(24*time.Hour).UTC().Format(time.RFC3339),
				time.Now().Add(-24*time.Hour).UTC().Format(time.RFC3339),
				time.Now().Add(36*time.Hour).UTC().Format("2006-01-02T15:04:05.0000000"))
		case r.URL.Path == "/v1.0/me/todo/lists/flagged/tasks":
			fmt.Fprint(w, `{"value":[{"id":"mail-1","title":"Follow up","status":"notStarted","importance":"low","linkedResources":[{"webUrl":"https://outlook.office.com/mail/item"}]},{"id":"mail-fallback","title":"Flagged without link","status":"notStarted","importance":"medium"}]}`)
		case r.URL.Path == "/v1.0/me/planner/tasks":
			fmt.Fprintf(w, `{"value":[
				{"id":"plan-critical","title":"Critical","priority":1,"percentComplete":0},
				{"id":"plan-high","title":"High","priority":3,"percentComplete":25},
				{"id":"plan-medium","title":"Medium","priority":6,"percentComplete":0},
				{"id":"plan-low","title":"Low","priority":9,"percentComplete":0},
				{"id":"plan-due","title":"Due soon planner","priority":9,"percentComplete":0,"dueDateTime":%q},
				{"id":"plan-done","title":"Complete","priority":1,"percentComplete":100}
			]}`, time.Now().Add(24*time.Hour).UTC().Format(time.RFC3339))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	p := &Plugin{BaseURL: server.URL + "/v1.0", HTTPClient: server.Client()}
	getenv := func(key string) string {
		if key == "M365_ACCESS_TOKEN" {
			return "test-token"
		}
		return ""
	}
	fast, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if fast.PruneMissing {
		t.Fatal("fast sync must not prune missing items")
	}
	fastItems := itemMap(fast.Items)
	for _, id := range []string{"todo-high", "todo-urgent", "todo-overdue", "todo-due", "mail-1", "mail-fallback", "plan-critical", "plan-high", "plan-due"} {
		if _, ok := fastItems[id]; !ok {
			t.Errorf("fast sync missing %q; got %v", id, itemIDs(fast.Items))
		}
	}
	for _, id := range []string{"todo-low", "todo-complete", "plan-medium", "plan-low", "plan-done"} {
		if _, ok := fastItems[id]; ok {
			t.Errorf("fast sync unexpectedly included %q", id)
		}
	}
	assertItem(t, fastItems["todo-high"], "todo", plugins.PriorityHigh, []string{"Work"}, "https://to-do.office.com/tasks/id/todo-high/details")
	assertItem(t, fastItems["todo-urgent"], "todo", plugins.PriorityCritical, []string{"Work"}, "https://to-do.office.com/tasks/id/todo-urgent/details")
	assertItem(t, fastItems["todo-overdue"], "todo", plugins.PriorityCritical, []string{"Work"}, "https://to-do.office.com/tasks/id/todo-overdue/details")
	assertItem(t, fastItems["mail-1"], "flagged_email", plugins.PriorityLow, []string{"Flagged Email"}, "https://outlook.office.com/mail/item")
	assertItem(t, fastItems["mail-fallback"], "flagged_email", plugins.PriorityMedium, []string{"Flagged Email"}, "https://to-do.office.com/tasks/flagged")
	assertItem(t, fastItems["plan-critical"], "planner_task", plugins.PriorityCritical, []string{"Planner"}, "https://tasks.office.com/Home/Task/plan-critical")
	assertItem(t, fastItems["plan-high"], "planner_task", plugins.PriorityHigh, []string{"Planner"}, "https://tasks.office.com/Home/Task/plan-high")
	if fastItems["todo-due"].DueAt == nil {
		t.Fatal("due-soon To Do task should have a parsed due date")
	}

	full, err := p.Sync(context.Background(), plugins.SyncModeFull, plugins.PluginConfig{}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if !full.PruneMissing {
		t.Fatal("full sync must prune missing items")
	}
	fullItems := itemMap(full.Items)
	if len(fullItems) != 12 || len(full.Items) != len(fullItems) {
		t.Fatalf("full sync returned %d unique items in %d entries; want 12: %v", len(fullItems), len(full.Items), itemIDs(full.Items))
	}
	assertItem(t, fullItems["todo-low"], "todo", plugins.PriorityLow, []string{"Work"}, "https://to-do.office.com/tasks/id/todo-low/details")
	assertItem(t, fullItems["plan-medium"], "planner_task", plugins.PriorityMedium, []string{"Planner"}, "https://tasks.office.com/Home/Task/plan-medium")
	assertItem(t, fullItems["plan-low"], "planner_task", plugins.PriorityLow, []string{"Planner"}, "https://tasks.office.com/Home/Task/plan-low")
	if fullItems["todo-low"].Summary != "ordinary" {
		t.Errorf("To Do body summary = %q", fullItems["todo-low"].Summary)
	}
}

func TestSyncPlannerGracefulSkip(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/me/todo/lists":
			fmt.Fprint(w, `{"value":[{"id":"list","displayName":"Personal"}]}`)
		case "/v1.0/me/todo/lists/list/tasks":
			fmt.Fprint(w, `{"value":[{"id":"todo-1","title":"Task","status":"notStarted"}]}`)
		case "/v1.0/me/planner/tasks":
			http.Error(w, "Planner license unavailable", http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := &Plugin{BaseURL: server.URL + "/v1.0", HTTPClient: server.Client()}
	result, err := p.Sync(context.Background(), plugins.SyncModeFull, plugins.PluginConfig{}, tokenLookup)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 || result.Items[0].ExternalID != "todo-1" {
		t.Fatalf("expected successful To Do item despite Planner 403, got %+v", result.Items)
	}
	if !result.PruneMissing || !strings.Contains(strings.ToLower(result.Message), "planner") {
		t.Fatalf("expected full-prune result and Planner skip message, got %+v", result)
	}
}

func TestSyncUnauthorizedAndTodoForbiddenErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		wantErr string
	}{
		{name: "unauthorized", status: http.StatusUnauthorized, wantErr: "M365_ACCESS_TOKEN is expired or invalid"},
		{name: "todo forbidden", status: http.StatusForbidden, wantErr: "Tasks.Read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "denied", tt.status)
			}))
			defer server.Close()
			p := &Plugin{BaseURL: server.URL, HTTPClient: server.Client()}
			_, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, tokenLookup)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Sync error = %v; want substring %q", err, tt.wantErr)
			}
		})
	}
}

func TestSyncConfigurationAndSettings(t *testing.T) {
	p := New()
	_, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, nil)
	if err == nil || !strings.Contains(err.Error(), "M365_ACCESS_TOKEN") {
		t.Fatalf("expected clear configuration error, got %v", err)
	}

	requests := make([]string, 0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path)
		fmt.Fprint(w, `{"value":[]}`)
	}))
	defer server.Close()
	p = &Plugin{BaseURL: server.URL, HTTPClient: server.Client()}
	result, err := p.Sync(context.Background(), plugins.SyncModeFull, plugins.PluginConfig{
		Settings: map[string]any{"include_todo": false, "include_planner": false},
	}, tokenLookup)
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 0 || !result.PruneMissing {
		t.Fatalf("disabled sources made requests or wrong prune result: requests=%v result=%+v", requests, result)
	}
}

func TestParseGraphDateTime(t *testing.T) {
	cases := []struct {
		name  string
		value string
	}{
		{name: "Graph fractional seconds", value: "2026-02-03T04:05:06.1234567"},
		{name: "RFC3339Nano", value: "2026-02-03T04:05:06.123456789Z"},
		{name: "RFC3339", value: "2026-02-03T04:05:06Z"},
		{name: "no zone", value: "2026-02-03T04:05:06"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseGraphDateTime(tc.value); got == nil {
				t.Fatalf("could not parse %q", tc.value)
			}
		})
	}
	if got := parseGraphDateTime(""); got != nil {
		t.Fatalf("empty date parsed as %v", got)
	}
}

func tokenLookup(key string) string {
	if key == "M365_ACCESS_TOKEN" {
		return "test-token"
	}
	return ""
}

func itemMap(items []plugins.Item) map[string]plugins.Item {
	result := make(map[string]plugins.Item, len(items))
	for _, item := range items {
		result[item.ExternalID] = item
	}
	return result
}

func itemIDs(items []plugins.Item) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ExternalID)
	}
	return ids
}

func assertItem(t *testing.T, item plugins.Item, kind string, priority plugins.Priority, labels []string, itemURL string) {
	t.Helper()
	if item.Kind != kind || item.Priority != priority || item.URL != itemURL {
		t.Errorf("item %q kind/priority/url = %q/%q/%q; want %q/%q/%q", item.ExternalID, item.Kind, item.Priority, item.URL, kind, priority, itemURL)
	}
	if len(item.Labels) != len(labels) {
		t.Errorf("item %q labels = %v; want %v", item.ExternalID, item.Labels, labels)
		return
	}
	for i := range labels {
		if item.Labels[i] != labels[i] {
			t.Errorf("item %q labels = %v; want %v", item.ExternalID, item.Labels, labels)
			break
		}
	}
	if item.ID != plugins.MakeItemID("microsoft365", item.ExternalID) {
		t.Errorf("item ID = %q", item.ID)
	}
}
