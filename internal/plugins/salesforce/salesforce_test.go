package salesforce

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

func TestIsConfigured(t *testing.T) {
	p := New()
	if p.IsConfigured(nil) || p.IsConfigured(func(string) string { return "" }) {
		t.Fatal("configured with no credentials")
	}
	if !p.IsConfigured(func(key string) string {
		if key == "SALESFORCE_ACCESS_TOKEN" || key == "SALESFORCE_INSTANCE_URL" {
			return "configured"
		}
		return ""
	}) {
		t.Fatal("manual credentials should configure Salesforce")
	}
	if !p.IsConfigured(func(key string) string {
		if key == "SALESFORCE_AUTH_MODE" {
			return "SF_CLI"
		}
		return ""
	}) {
		t.Fatal("sf_cli mode should configure Salesforce case-insensitively")
	}
}

func TestFastAndFullSOQLSync(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/services/data/v60.0/query" {
			t.Errorf("request path = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-access" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		queries = append(queries, r.URL.Query().Get("q"))
		fmt.Fprint(w, `{"totalSize":2,"done":true,"records":[
			{"Id":"500/A","CaseNumber":"10001","Subject":"Escalated issue","Description":"  urgent customer impact  ","Priority":"Normal","Status":"New","IsEscalated":true,"LastModifiedDate":"2026-12-20T12:00:00.000+0000","CreatedDate":"2026-12-19T12:00:00.000+0000","Owner":{"Name":"Support Team"}},
			{"Id":"500B","CaseNumber":"10002","Subject":"High issue","Description":"Description","Priority":"High","Status":"Working","IsEscalated":false,"LastModifiedDate":"2026-12-21T12:00:00.000+0000","CreatedDate":"2026-12-18T12:00:00.000+0000","Owner":{"Name":"Ada"}}
		]}`)
	}))
	defer server.Close()

	p := New()
	p.BaseURL, p.HTTPClient = server.URL+"/", server.Client()
	getenv := func(key string) string {
		switch key {
		case "SALESFORCE_ACCESS_TOKEN":
			return "test-access"
		case "SALESFORCE_INSTANCE_URL":
			return "https://ignored.example"
		}
		return ""
	}
	fast, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if len(fast.Items) != 2 || fast.PruneMissing {
		t.Fatalf("fast result items=%d prune=%v", len(fast.Items), fast.PruneMissing)
	}
	first := fast.Items[0]
	if first.ID != "salesforce:500/A" || first.ExternalID != "10001" ||
		first.Title != "Case #10001: Escalated issue" || first.Summary != "urgent customer impact" ||
		first.URL != server.URL+"/lightning/r/Case/500%2FA/view" ||
		first.Kind != "case" || first.Priority != plugins.PriorityCritical ||
		first.Status != "New" || strings.Join(first.Labels, ",") != "Escalated,Support Team" ||
		first.Author != "Support Team" {
		t.Errorf("escalated item mapping = %+v", first)
	}
	if !first.SourceUpdatedAt.Equal(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)) ||
		!first.FirstSeenAt.Equal(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("case timestamps = updated %s created %s", first.SourceUpdatedAt, first.FirstSeenAt)
	}
	if fast.Items[1].Priority != plugins.PriorityHigh || strings.Join(fast.Items[1].Labels, ",") != "Ada" {
		t.Errorf("high-priority item = %+v", fast.Items[1])
	}
	if len(queries) != 1 || !strings.Contains(queries[0], "Priority IN ('Critical','High','P1','Urgent') OR IsEscalated = true") ||
		!strings.Contains(queries[0], "LIMIT 50") {
		t.Fatalf("fast query = %#v", queries)
	}

	queries = nil
	full, err := p.Sync(context.Background(), plugins.SyncModeFull, plugins.PluginConfig{}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if !full.PruneMissing || len(full.Items) != 2 || len(queries) != 1 ||
		strings.Contains(queries[0], "Priority IN") || !strings.Contains(queries[0], "WHERE IsClosed = false") ||
		!strings.Contains(queries[0], "LIMIT 100") {
		t.Fatalf("full result=%+v queries=%#v", full, queries)
	}
}

func TestQueueFilterEscapesSOQLLiteral(t *testing.T) {
	var query string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query().Get("q")
		fmt.Fprint(w, `{"records":[]}`)
	}))
	defer server.Close()
	p := New()
	p.BaseURL, p.HTTPClient = server.URL, server.Client()
	_, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, func(key string) string {
		switch key {
		case "SALESFORCE_ACCESS_TOKEN":
			return "token"
		case "SALESFORCE_INSTANCE_URL":
			return server.URL
		case "SALESFORCE_QUEUE_FILTER":
			return "O'Brien"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, "Owner.Name LIKE '%O\\'Brien%'") {
		t.Fatalf("queue filter was not escaped: %s", query)
	}
}

func TestSFCLIAuthMode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cli-access" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		fmt.Fprint(w, `{"records":[]}`)
	}))
	defer server.Close()
	p := New()
	p.SFCLIFunc = func(_ context.Context, target string) (SFAuthInfo, error) {
		if target != "my-org" {
			t.Errorf("target org = %q", target)
		}
		return SFAuthInfo{Alias: "my-org", Username: "user@example.com", InstanceURL: server.URL, AccessToken: "cli-access"}, nil
	}
	result, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, func(key string) string {
		if key == "SALESFORCE_AUTH_MODE" {
			return "sf_cli"
		}
		if key == "SALESFORCE_SF_ORG" {
			return "my-org"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 0 || result.PruneMissing {
		t.Fatalf("result = %+v", result)
	}
}

func TestParseSFOrgAndDisplayJSON(t *testing.T) {
	orgs, err := parseSFOrgs([]byte(`{"status":0,"result":{
		"nonScratchOrgs":[{"alias":"prod","username":"prod@example.com","instanceUrl":"https://prod.my.salesforce.com","isDefaultUsername":true,"connectedStatus":"Connected"}],
		"scratchOrgs":[{"username":"dev@example.com","instanceUrl":"https://dev.my.salesforce.com","connectedStatus":"Connected"}],
		"other":[{"alias":"other","username":"other@example.com","instanceUrl":"https://other.my.salesforce.com","connected":false}]
	}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(orgs) != 3 || orgs[0].Alias != "prod" || !orgs[0].IsDefault || !orgs[0].Connected ||
		orgs[1].Username != "dev@example.com" || !orgs[1].Connected || orgs[2].Connected {
		t.Fatalf("org list = %+v", orgs)
	}
	info, err := parseSFAuthInfo([]byte(`{"status":0,"result":{"accessToken":"hidden-token","instanceUrl":"https://prod.my.salesforce.com","username":"prod@example.com","alias":"prod"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if info.AccessToken != "hidden-token" || info.InstanceURL != "https://prod.my.salesforce.com" ||
		info.Username != "prod@example.com" || info.Alias != "prod" {
		t.Fatalf("auth info = %+v", info)
	}
	encoded, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "hidden-token") {
		t.Fatalf("auth JSON leaked access token: %s", encoded)
	}
	if _, err := parseSFAuthInfo([]byte(`{"result":{}}`)); err == nil || !strings.Contains(err.Error(), "sf org login web") {
		t.Fatalf("missing CLI auth error = %v", err)
	}
}

func TestUnauthorizedResponseIsActionable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "expired", http.StatusUnauthorized)
	}))
	defer server.Close()
	p := New()
	p.BaseURL, p.HTTPClient = server.URL, server.Client()
	_, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, func(key string) string {
		switch key {
		case "SALESFORCE_ACCESS_TOKEN":
			return "secret-token"
		case "SALESFORCE_INSTANCE_URL":
			return server.URL
		default:
			return ""
		}
	})
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("401 error = %v", err)
	}
}

func TestListViewResolutionByNameAndURL(t *testing.T) {
	var seenQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/services/data/v60.0/sobjects/Case/listviews":
			fmt.Fprint(w, `{"listviews":[{"id":"00B000000000001","developerName":"PR_Dev","label":"PR Dev"}]}`)
		case "/services/data/v60.0/sobjects/Case/listviews/00B000000000001/describe":
			fmt.Fprint(w, `{"query":"SELECT Id, CaseNumber, Subject FROM Case WHERE Internal_Queue__c = 'PR Dev' AND Status != 'Closed' ORDER BY Priority ASC"}`)
		case "/services/data/v60.0/query":
			seenQuery = r.URL.Query().Get("q")
			fmt.Fprint(w, `{"records":[{"Id":"5001","CaseNumber":"00274698","Subject":"Import performance","Priority":"Critical","Status":"New","Owner":{"Name":"Ryan Roper"}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	for _, filterVal := range []string{"PR Dev", "PR_Dev", "https://imagetrendsf.lightning.force.com/lightning/o/Case/list?filterName=PR_Dev"} {
		seenQuery = ""
		p := New()
		p.BaseURL, p.HTTPClient = server.URL, server.Client()
		res, err := p.Sync(context.Background(), plugins.SyncModeFull, plugins.PluginConfig{}, func(key string) string {
			switch key {
			case "SALESFORCE_ACCESS_TOKEN":
				return "tok"
			case "SALESFORCE_INSTANCE_URL":
				return server.URL
			case "SALESFORCE_QUEUE_FILTER":
				return filterVal
			default:
				return ""
			}
		})
		if err != nil {
			t.Fatalf("filter %q failed: %v", filterVal, err)
		}
		if len(res.Items) != 1 || !strings.Contains(seenQuery, "Internal_Queue__c = 'PR Dev' AND Status != 'Closed'") {
			t.Fatalf("filter %q query=%q items=%d", filterVal, seenQuery, len(res.Items))
		}
		if !strings.Contains(res.Message, `List View "PR Dev"`) {
			t.Fatalf("filter %q message=%q", filterVal, res.Message)
		}
	}
	// Also test comma-separated multiple List Views with deduplication
	p := New()
	p.BaseURL, p.HTTPClient = server.URL, server.Client()
	multiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/services/data/v60.0/sobjects/Case/listviews":
			fmt.Fprint(w, `{"listviews":[{"id":"00B1","developerName":"PR_Dev","label":"PR Dev"},{"id":"00B2","developerName":"Escalations","label":"Escalations"}]}`)
		case "/services/data/v60.0/sobjects/Case/listviews/00B1/describe":
			fmt.Fprint(w, `{"query":"SELECT Id FROM Case WHERE Internal_Queue__c = 'PR Dev'"}`)
		case "/services/data/v60.0/sobjects/Case/listviews/00B2/describe":
			fmt.Fprint(w, `{"query":"SELECT Id FROM Case WHERE IsEscalated = true"}`)
		case "/services/data/v60.0/query":
			q := r.URL.Query().Get("q")
			if strings.Contains(q, "PR Dev") {
				fmt.Fprint(w, `{"records":[{"Id":"5001","CaseNumber":"001","Subject":"Shared Case","Priority":"Critical"},{"Id":"5002","CaseNumber":"002","Subject":"PR Dev Case","Priority":"High"}]}`)
				return
			}
			fmt.Fprint(w, `{"records":[{"Id":"5001","CaseNumber":"001","Subject":"Shared Case","Priority":"Critical"},{"Id":"5003","CaseNumber":"003","Subject":"Escalation Case","Priority":"Critical"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer multiServer.Close()
	p.BaseURL, p.HTTPClient = multiServer.URL, multiServer.Client()
	multiRes, err := p.Sync(context.Background(), plugins.SyncModeFull, plugins.PluginConfig{}, func(key string) string {
		switch key {
		case "SALESFORCE_ACCESS_TOKEN":
			return "tok"
		case "SALESFORCE_INSTANCE_URL":
			return multiServer.URL
		case "SALESFORCE_QUEUE_FILTER":
			return "PR Dev, Escalations"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatalf("multi List View sync failed: %v", err)
	}
	if len(multiRes.Items) != 3 || !strings.Contains(multiRes.Message, "PR Dev, Escalations") {
		t.Fatalf("multi List View result = %d items, msg=%q", len(multiRes.Items), multiRes.Message)
	}
}

func TestSFCLIRedactedTokenUsesShowAccessTokenAndDataQueryFallback(t *testing.T) {
	var calls []string
	info, err := testSFCLIWith(context.Background(), "work", func(_ context.Context, args ...string) ([]byte, error) {
		cmd := strings.Join(args, " ")
		calls = append(calls, cmd)
		if strings.HasPrefix(cmd, "org display") {
			return []byte(`{"result":{"accessToken":"[REDACTED]","instanceUrl":"https://imagetrendsf.my.salesforce.com","username":"user@imagetrend.com","alias":"work"}}`), nil
		}
		if strings.HasPrefix(cmd, "org auth show-access-token") {
			return []byte(`{"result":{"accessToken":"00DrealToken123"}}`), nil
		}
		return nil, fmt.Errorf("unexpected command %s", cmd)
	}, nil)
	if err != nil {
		t.Fatalf("redacted token test failed: %v", err)
	}
	if info.AccessToken != "00DrealToken123" || info.InstanceURL != "https://imagetrendsf.my.salesforce.com" {
		t.Fatalf("info = %+v", info)
	}
	if len(calls) != 2 || !strings.Contains(calls[1], "org auth show-access-token") {
		t.Fatalf("calls = %#v", calls)
	}

	// Verify Sync falls back to sf data query when access token remains empty/redacted
	p := New()
	p.SFCLIFunc = func(context.Context, string) (SFAuthInfo, error) {
		return SFAuthInfo{Alias: "work", Username: "user@imagetrend.com", InstanceURL: "https://imagetrendsf.my.salesforce.com"}, nil
	}
	p.SFQueryFunc = func(_ context.Context, targetOrg, soql string) ([]caseRecord, error) {
		if targetOrg != "work" || !strings.Contains(soql, "FROM Case") {
			t.Errorf("unexpected sf query targetOrg=%q soql=%q", targetOrg, soql)
		}
		return []caseRecord{{ID: "5001", CaseNumber: "00012345", Subject: "Escalated case", Priority: "High", IsEscalated: true}}, nil
	}
	res, err := p.Sync(context.Background(), plugins.SyncModeFull, plugins.PluginConfig{}, func(key string) string {
		if key == "SALESFORCE_AUTH_MODE" {
			return "sf_cli"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("Sync fallback via sf data query failed: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].Title != "Case #00012345: Escalated case" {
		t.Fatalf("items = %+v", res.Items)
	}
}

func TestSFCLIFallbackToConnectedOrg(t *testing.T) {
	var calls []string
	info, err := testSFCLIWith(context.Background(), "", func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		if len(calls) == 1 {
			return nil, fmt.Errorf("no default org")
		}
		return []byte(`{"result":{"accessToken":"fallback-tok","instanceUrl":"https://imagetrendsf.my.salesforce.com","username":"user@imagetrend.com","alias":"work"}}`), nil
	}, func(context.Context) ([]SFOrg, error) {
		return []SFOrg{
			{Alias: "old", Username: "old@example.com", Connected: false},
			{Alias: "work", Username: "user@imagetrend.com", Connected: true},
		}, nil
	})
	if err != nil {
		t.Fatalf("fallback failed: %v", err)
	}
	if info.AccessToken != "fallback-tok" || info.Alias != "work" {
		t.Fatalf("info = %+v", info)
	}
	if len(calls) != 2 || !strings.Contains(calls[1], "--target-org work") {
		t.Fatalf("calls = %#v", calls)
	}
}

func TestCasePriority(t *testing.T) {
	for _, test := range []struct {
		name      string
		priority  string
		escalated bool
		want      plugins.Priority
	}{
		{"escalated", "Low", true, plugins.PriorityCritical},
		{"critical", "Critical", false, plugins.PriorityCritical},
		{"P1", "P1 - Urgent", false, plugins.PriorityCritical},
		{"high", "High", false, plugins.PriorityHigh},
		{"P2", "P2", false, plugins.PriorityHigh},
		{"low", "Low", false, plugins.PriorityLow},
		{"P4", "P4", false, plugins.PriorityLow},
		{"default", "Normal", false, plugins.PriorityMedium},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := casePriority(test.priority, test.escalated); got != test.want {
				t.Errorf("casePriority(%q, %v) = %q, want %q", test.priority, test.escalated, got, test.want)
			}
		})
	}
}
