package ado

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

func TestBuildWorkItemsWIQLStateFilters(t *testing.T) {
	def := buildWorkItemsWIQL(nil, nil, nil)
	for _, state := range []string{"'Released'", "'Completed'", "'Deployed'", "'Cancelled'", "'Done'"} {
		if !strings.Contains(def, state) {
			t.Errorf("default WIQL %q missing excluded state %s", def, state)
		}
	}
	customExclude := buildWorkItemsWIQL([]string{"Web"}, parseStateList("Released, Won't Fix"), nil)
	if !strings.Contains(customExclude, "[System.State] NOT IN ('Released', 'Won''t Fix')") ||
		!strings.Contains(customExclude, "[System.TeamProject] = 'Web'") {
		t.Errorf("custom exclude WIQL = %q", customExclude)
	}
	multiProj := buildWorkItemsWIQL([]string{"Web", "Platform"}, nil, parseStateList("Active, In Progress"))
	if !strings.Contains(multiProj, "[System.State] IN ('Active', 'In Progress')") ||
		!strings.Contains(multiProj, "[System.TeamProject] IN ('Web', 'Platform')") ||
		strings.Contains(multiProj, "NOT IN") {
		t.Errorf("multi-project include WIQL = %q", multiProj)
	}
}

func TestAuthSpecAndConfiguration(t *testing.T) {
	p := New()
	spec := p.AuthSpec()
	if spec.ProviderName != "Azure DevOps" || spec.EnvKey != "ADO_PAT" {
		t.Fatalf("unexpected AuthSpec: %+v", spec)
	}
	if len(spec.Scopes) != 2 || spec.Scopes[0] != "Code: Read" || spec.Scopes[1] != "Work Items: Read" {
		t.Fatalf("AuthSpec scopes = %#v", spec.Scopes)
	}
	if len(spec.AdditionalFields) != 4 ||
		spec.AdditionalFields[0].EnvKey != "ADO_ORG_URL" || !spec.AdditionalFields[0].Required ||
		spec.AdditionalFields[1].EnvKey != "ADO_PROJECT" || spec.AdditionalFields[1].Required ||
		spec.AdditionalFields[2].EnvKey != "ADO_EXCLUDE_STATES" || spec.AdditionalFields[2].Required ||
		spec.AdditionalFields[3].EnvKey != "ADO_INCLUDE_STATES" || spec.AdditionalFields[3].Required {
		t.Fatalf("AuthSpec fields = %#v", spec.AdditionalFields)
	}
	if p.IsConfigured(nil) || p.IsConfigured(func(string) string { return " " }) {
		t.Fatal("configured without required credentials")
	}
	if !p.IsConfigured(testEnv("token", "https://dev.azure.com/org", "")) {
		t.Fatal("not configured with PAT and organization URL")
	}
	if !p.IsConfigured(func(key string) string {
		if key == "ADO_ORG_URL" {
			return "https://dev.azure.com/org"
		}
		if key == "ADO_AUTH_MODE" {
			return "AZ_CLI"
		}
		return ""
	}) {
		t.Fatal("not configured with Azure CLI SSO and organization URL")
	}
}

func TestAzureCLISyncUsesBearerAuthentication(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer azure-cli-token" {
			t.Errorf("Authorization = %q, want Azure CLI Bearer token", got)
		}
		switch {
		case r.URL.Path == "/_apis/connectionData":
			fmt.Fprint(w, `{"authenticatedUser":{"id":"user-123","providerDisplayName":"Ada"}}`)
		case strings.HasSuffix(r.URL.Path, "/_apis/git/pullrequests"):
			fmt.Fprint(w, `{"value":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := New()
	p.BaseURL, p.HTTPClient = server.URL, server.Client()
	p.AzTokenFunc = func(context.Context) (string, error) { return "azure-cli-token", nil }
	result, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, func(key string) string {
		switch key {
		case "ADO_AUTH_MODE":
			return "az_cli"
		case "ADO_ORG_URL":
			return "https://dev.azure.com/org"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 0 || result.PruneMissing {
		t.Fatalf("result = %+v", result)
	}
}

func TestFastSyncPullRequestsAndDeduplication(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertADOAuth(t, r)
		switch {
		case r.URL.Path == "/_apis/connectionData":
			if r.URL.Query().Get("api-version") != "7.1-preview" {
				t.Errorf("connectionData query = %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"authenticatedUser":{"id":"user-123","providerDisplayName":"Ada"}}`)
		case r.URL.EscapedPath() == "/My%20Project/_apis/git/pullrequests":
			query := r.URL.Query()
			calls = append(calls, query.Get("searchCriteria.reviewerId")+":"+query.Get("searchCriteria.creatorId"))
			if query.Get("searchCriteria.status") != "active" || query.Get("api-version") != "7.1" {
				t.Errorf("PR query = %v", query)
			}
			if query.Get("searchCriteria.reviewerId") != "" {
				fmt.Fprint(w, `{"value":[
					{"pullRequestId":1,"title":"HOTFIX: urgent","description":" Review me ","createdBy":{"displayName":"Reviewer PR"},"repository":{"name":"repo name","project":{"name":"My Project"}},"isDraft":false,"creationDate":"2026-12-01T10:00:00Z","sourceRefName":"refs/heads/feature/a","targetRefName":"refs/heads/main","labels":[{"name":"active-label","active":true},{"name":"inactive-label","active":false}]},
					{"pullRequestId":2,"title":"Draft PR","createdBy":{"displayName":"Dev"},"repository":{"name":"repo","project":{"name":"My Project"}},"isDraft":true,"creationDate":"2026-12-02T10:00:00Z"}
				]}`)
			} else if query.Get("searchCriteria.creatorId") != "" {
				fmt.Fprint(w, `{"value":[
					{"pullRequestId":1,"title":"HOTFIX: urgent","createdBy":{"displayName":"Author"},"repository":{"name":"repo name","project":{"name":"My Project"}},"creationDate":"2026-12-01T10:00:00Z"},
					{"pullRequestId":3,"title":"Normal authored PR","createdBy":{"displayName":"Ada"},"repository":{"name":"repo","project":{"name":"My Project"}},"creationDate":"2026-12-03T10:00:00Z"}
				]}`)
			} else {
				t.Errorf("missing PR filter: %v", query)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	p := New()
	p.BaseURL = " " + server.URL + "/// "
	result, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, testEnv("pat", "https://unused.example///", " My Project "))
	if err != nil {
		t.Fatal(err)
	}
	if result.PruneMissing || len(result.Items) != 3 {
		t.Fatalf("result items=%d prune=%v", len(result.Items), result.PruneMissing)
	}
	if len(calls) != 2 || calls[0] != "user-123:" || calls[1] != ":user-123" {
		t.Fatalf("PR calls = %#v", calls)
	}
	review := result.Items[0]
	if review.ID != "ado:pr-1" || review.ExternalID != "pr-1" || review.Kind != "pr_review" ||
		review.Priority != plugins.PriorityCritical || review.Summary != "Review me" ||
		review.Author != "Reviewer PR" || review.URL != server.URL+"/My%20Project/_git/repo%20name/pullrequest/1" {
		t.Errorf("review item = %+v", review)
	}
	if len(review.Labels) != 1 || review.Labels[0] != "active-label" ||
		review.Metadata["source_branch"] != "feature/a" || review.Metadata["target_branch"] != "main" {
		t.Errorf("review labels/metadata = %#v / %#v", review.Labels, review.Metadata)
	}
	if result.Items[1].Status != "draft" || result.Items[1].Priority != plugins.PriorityLow ||
		len(result.Items[1].Labels) != 1 || result.Items[1].Labels[0] != "draft" {
		t.Errorf("draft item = %+v", result.Items[1])
	}
	if result.Items[2].Kind != "pr" || result.Items[2].Priority != plugins.PriorityMedium {
		t.Errorf("authored item = %+v", result.Items[2])
	}
	if !strings.Contains(result.Message, "Synced 3 Azure DevOps items") || !strings.Contains(result.Message, "Ada") {
		t.Errorf("Message = %q", result.Message)
	}
}

func TestFullSyncWorkItemsAndProjectScope(t *testing.T) {
	const project = "O'Brien Project"
	var wiql string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertADOAuth(t, r)
		switch {
		case r.URL.Path == "/_apis/connectionData":
			fmt.Fprint(w, `{"authenticatedUser":{"id":"u1","providerDisplayName":"Ada"}}`)
		case strings.HasSuffix(r.URL.Path, "/_apis/git/pullrequests"):
			fmt.Fprint(w, `{"value":[]}`)
		case strings.HasSuffix(r.URL.Path, "/_apis/wit/wiql"):
			if r.Method != http.MethodPost || r.URL.Query().Get("api-version") != "7.1" {
				t.Errorf("WIQL request = %s %s", r.Method, r.URL.String())
			}
			var body struct {
				Query string `json:"query"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			wiql = body.Query
			fmt.Fprint(w, `{"workItems":[{"id":10},{"id":11}]}`)
		case r.URL.Path == "/_apis/wit/workitems":
			if r.URL.Query().Get("ids") != "10,11" {
				t.Errorf("work item ids = %q", r.URL.Query().Get("ids"))
			}
			fields := r.URL.Query().Get("fields")
			for _, required := range []string{"System.Description", "System.CreatedDate", "Microsoft.VSTS.Scheduling.DueDate"} {
				if !strings.Contains(fields, required) {
					t.Errorf("missing field %q from fields query", required)
				}
			}
			fmt.Fprint(w, `{"value":[
				{"id":10,"fields":{"System.Title":"Fix it","System.Description":"<p>Hello&nbsp; <b>world</b> &amp; all</p>","System.State":"Active","System.WorkItemType":"Bug","System.TeamProject":"O'Brien Project","System.CreatedBy":{"displayName":"Dev"},"System.ChangedDate":"2026-12-10T12:00:00Z","System.CreatedDate":"2026-12-01T12:00:00Z","System.Tags":"one; two ;","Microsoft.VSTS.Common.Priority":2,"Microsoft.VSTS.Common.Severity":"1 - Critical","Microsoft.VSTS.Scheduling.DueDate":"2026-12-31T23:59:00Z"}},
				{"id":11,"fields":{"System.Title":"Low item","System.WorkItemType":"User Story","System.TeamProject":"O'Brien Project","System.State":"New","Microsoft.VSTS.Common.Priority":4,"Microsoft.VSTS.Scheduling.TargetDate":"2027-01-15T00:00:00Z"}}
			]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	p := New()
	p.BaseURL = server.URL
	result, err := p.Sync(context.Background(), plugins.SyncModeFull, plugins.PluginConfig{}, testEnv("pat", server.URL, project))
	if err != nil {
		t.Fatal(err)
	}
	if !result.PruneMissing || len(result.Items) != 2 {
		t.Fatalf("result items=%d prune=%v", len(result.Items), result.PruneMissing)
	}
	if !strings.Contains(wiql, "[System.TeamProject] = 'O''Brien Project'") ||
		!strings.Contains(wiql, "ORDER BY [Microsoft.VSTS.Common.Priority] ASC") {
		t.Errorf("WIQL = %q", wiql)
	}
	bug := result.Items[0]
	if bug.ID != "ado:wi-10" || bug.Kind != "bug" || bug.Title != "#10: Fix it" ||
		bug.Summary != "Hello world & all" || bug.Priority != plugins.PriorityCritical ||
		bug.Author != "Dev" || bug.Status != "Active" ||
		bug.URL != server.URL+"/O%27Brien%20Project/_workitems/edit/10" {
		t.Errorf("bug mapping = %+v", bug)
	}
	if bug.DueAt == nil || !bug.DueAt.Equal(time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)) {
		t.Errorf("DueAt = %v", bug.DueAt)
	}
	if strings.Join(bug.Labels, ",") != "one,two,Bug" ||
		bug.Metadata["project"] != project || bug.Metadata["work_item_type"] != "Bug" {
		t.Errorf("bug labels/metadata = %#v / %#v", bug.Labels, bug.Metadata)
	}
	story := result.Items[1]
	if story.Kind != "user_story" || story.Priority != plugins.PriorityLow ||
		story.DueAt == nil || !story.DueAt.Equal(time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("story mapping = %+v", story)
	}
	if !strings.Contains(result.Message, "Synced 2 Azure DevOps items") {
		t.Errorf("Message = %q", result.Message)
	}
}

func TestPartialScopeForbidden(t *testing.T) {
	for _, test := range []struct {
		name        string
		forbiddenAt string
		wantNote    string
		wantItems   int
	}{
		{name: "work items forbidden", forbiddenAt: "wiql", wantNote: "Work Items: Read", wantItems: 1},
		{name: "pull requests forbidden", forbiddenAt: "pr", wantNote: "Code: Read", wantItems: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assertADOAuth(t, r)
				switch {
				case r.URL.Path == "/_apis/connectionData":
					fmt.Fprint(w, `{"authenticatedUser":{"id":"u1","providerDisplayName":"Ada"}}`)
				case strings.HasSuffix(r.URL.Path, "/_apis/git/pullrequests") && test.forbiddenAt == "pr":
					http.Error(w, "permission denied", http.StatusForbidden)
				case strings.HasSuffix(r.URL.Path, "/_apis/git/pullrequests"):
					fmt.Fprint(w, `{"value":[{"pullRequestId":5,"title":"Review","repository":{"name":"repo","project":{"name":"Project"}},"creationDate":"2026-12-01T10:00:00Z"}]}`)
				case strings.HasSuffix(r.URL.Path, "/_apis/wit/wiql") && test.forbiddenAt == "wiql":
					http.Error(w, "permission denied", http.StatusForbidden)
				case strings.HasSuffix(r.URL.Path, "/_apis/wit/wiql"):
					fmt.Fprint(w, `{"workItems":[{"id":8}]}`)
				case r.URL.Path == "/_apis/wit/workitems":
					fmt.Fprint(w, `{"value":[{"id":8,"fields":{"System.Title":"Assigned","System.WorkItemType":"Task","System.TeamProject":"Project","System.State":"Active"}}]}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			p := New()
			p.BaseURL = server.URL
			result, err := p.Sync(context.Background(), plugins.SyncModeFull, plugins.PluginConfig{}, testEnv("pat", server.URL, ""))
			if err != nil {
				t.Fatal(err)
			}
			if result.PruneMissing != true || len(result.Items) != test.wantItems {
				t.Fatalf("result = %+v", result)
			}
			if !strings.Contains(result.Message, test.wantNote) {
				t.Errorf("Message does not mention partial scope: %q", result.Message)
			}
		})
	}
}

func TestUnauthorizedConnectionData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertADOAuth(t, r)
		http.Error(w, "invalid PAT", http.StatusUnauthorized)
	}))
	defer server.Close()
	p := New()
	p.BaseURL = server.URL
	_, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, testEnv("pat", server.URL, ""))
	if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "connectionData") && !strings.Contains(err.Error(), "discover Azure DevOps user") {
		t.Fatalf("expected clear HTTP 401 error, got %v", err)
	}
}

func testEnv(token, orgURL, project string) plugins.EnvLookup {
	return func(key string) string {
		switch key {
		case "ADO_PAT":
			return token
		case "ADO_ORG_URL":
			return orgURL
		case "ADO_PROJECT":
			return project
		default:
			return ""
		}
	}
}

func assertADOAuth(t *testing.T, r *http.Request) {
	t.Helper()
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(":pat"))
	if got := r.Header.Get("Authorization"); got != want {
		t.Errorf("Authorization = %q, want %q", got, want)
	}
}
