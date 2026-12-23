package salesforce

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

type Plugin struct {
	BaseURL       string
	HTTPClient    *http.Client
	SFCLIFunc     func(context.Context, string) (SFAuthInfo, error)
	SFOrgListFunc func(context.Context) ([]SFOrg, error)
	SFQueryFunc   func(context.Context, string, string) ([]caseRecord, error)
}

type SFOrg struct {
	Alias       string `json:"alias,omitempty"`
	Username    string `json:"username"`
	InstanceURL string `json:"instance_url"`
	IsDefault   bool   `json:"is_default,omitempty"`
	Connected   bool   `json:"connected"`
}

type SFAuthInfo struct {
	Alias       string `json:"alias,omitempty"`
	Username    string `json:"username"`
	InstanceURL string `json:"instance_url"`
	AccessToken string `json:"-"`
}

func New() *Plugin { return &Plugin{} }

func (*Plugin) ID() string          { return "salesforce" }
func (*Plugin) DisplayName() string { return "Salesforce" }
func (*Plugin) Description() string {
	return "Escalated customer cases and SLA-sensitive support work."
}
func (*Plugin) Icon() string        { return "SF" }
func (*Plugin) AccentColor() string { return "#00A1E0" }
func (*Plugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName:  "Salesforce",
		Summary:       "Connect with an organization access token or reuse an authenticated Salesforce CLI session.",
		TokenURL:      "https://login.salesforce.com/lightning/setup/SetupOneHome/home",
		TokenURLLabel: "Open Salesforce Setup",
		Scopes:        []string{"API access (api)", "Refresh token/offline access when supported"},
		Steps: []string{
			"Sign in to your Salesforce organization and open Setup.",
			"Create or select a Connected App / External Client App with API access and an appropriately restricted integration user.",
			"Complete the OAuth authorization flow and obtain an access token; keep the integration user limited to the cases and fields it needs.",
			"Set SALESFORCE_ACCESS_TOKEN and SALESFORCE_INSTANCE_URL (for example, https://yourorg.my.salesforce.com), or use an authenticated sf CLI session.",
			"Optionally set SALESFORCE_QUEUE_FILTER to restrict queue-owned cases.",
		},
		EnvKey:           "SALESFORCE_ACCESS_TOKEN",
		TokenPlaceholder: "00D...!...",
		AdditionalFields: []plugins.AuthField{
			{EnvKey: "SALESFORCE_INSTANCE_URL", Label: "Salesforce instance URL", Placeholder: "https://yourorg.my.salesforce.com", Required: true, HelpText: "Use the HTTPS My Domain URL for your Salesforce organization."},
			{EnvKey: "SALESFORCE_QUEUE_FILTER", Label: "List View(s) or Queue filter", Placeholder: "PR Dev, Escalations, or List View URLs (comma-separated, optional)", Required: false, Pickable: true, HelpText: "Comma-separated Salesforce Case List View names/URLs (e.g. PR Dev, Tier 2) or Case Owner / Queue names."},
		},
	}
}

func (*Plugin) IsConfigured(getenv plugins.EnvLookup) bool {
	if getenv == nil {
		return false
	}
	return (strings.TrimSpace(getenv("SALESFORCE_ACCESS_TOKEN")) != "" &&
		strings.TrimSpace(getenv("SALESFORCE_INSTANCE_URL")) != "") ||
		strings.EqualFold(strings.TrimSpace(getenv("SALESFORCE_AUTH_MODE")), "sf_cli")
}

func (p *Plugin) ListSFOrgs(ctx context.Context) ([]SFOrg, error) {
	if p.SFOrgListFunc != nil {
		return p.SFOrgListFunc(ctx)
	}
	return listSFOrgs(ctx)
}

func (p *Plugin) TestSFCLI(ctx context.Context, targetOrg string) (SFAuthInfo, error) {
	if p.SFCLIFunc != nil {
		return p.SFCLIFunc(ctx, targetOrg)
	}
	return testSFCLI(ctx, targetOrg)
}

func (p *Plugin) ListFieldOptions(ctx context.Context, envKey string, getenv plugins.EnvLookup) ([]plugins.FieldOption, error) {
	if envKey != "SALESFORCE_QUEUE_FILTER" {
		return nil, nil
	}
	if !p.IsConfigured(getenv) {
		return nil, fmt.Errorf("connect Salesforce first to browse Case List Views")
	}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	token := strings.TrimSpace(getenv("SALESFORCE_ACCESS_TOKEN"))
	instanceURL := strings.TrimRight(strings.TrimSpace(getenv("SALESFORCE_INSTANCE_URL")), "/")
	useSFCLI := strings.EqualFold(strings.TrimSpace(getenv("SALESFORCE_AUTH_MODE")), "sf_cli")
	sfTargetOrg := strings.TrimSpace(getenv("SALESFORCE_SF_ORG"))
	if useSFCLI {
		info, err := p.TestSFCLI(ctx, sfTargetOrg)
		if err != nil {
			return nil, err
		}
		token = info.AccessToken
		instanceURL = strings.TrimRight(strings.TrimSpace(info.InstanceURL), "/")
		if sfTargetOrg == "" {
			if info.Alias != "" {
				sfTargetOrg = info.Alias
			} else {
				sfTargetOrg = info.Username
			}
		}
	} else if strings.TrimSpace(p.BaseURL) != "" {
		instanceURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	}
	client := p.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	listViews := p.fetchCaseListViews(ctx, client, instanceURL, token, useSFCLI, sfTargetOrg)
	options := make([]plugins.FieldOption, 0, len(listViews))
	seen := make(map[string]struct{}, len(listViews))
	for _, lv := range listViews {
		val := strings.TrimSpace(lv.Label)
		if val == "" {
			val = strings.TrimSpace(lv.DeveloperName)
		}
		if val == "" {
			continue
		}
		key := strings.ToLower(val)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		hint := ""
		if lv.DeveloperName != "" && !strings.EqualFold(lv.DeveloperName, val) {
			hint = lv.DeveloperName
		}
		options = append(options, plugins.FieldOption{Value: val, Label: val, Hint: hint})
	}
	return options, nil
}

func (p *Plugin) Sync(ctx context.Context, mode plugins.SyncMode, _ plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	if !p.IsConfigured(getenv) {
		return plugins.SyncResult{}, fmt.Errorf("Salesforce is not configured: set SALESFORCE_ACCESS_TOKEN and SALESFORCE_INSTANCE_URL or connect with the sf CLI")
	}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	token := strings.TrimSpace(getenv("SALESFORCE_ACCESS_TOKEN"))
	instanceURL := strings.TrimRight(strings.TrimSpace(getenv("SALESFORCE_INSTANCE_URL")), "/")
	useSFCLI := strings.EqualFold(strings.TrimSpace(getenv("SALESFORCE_AUTH_MODE")), "sf_cli")
	sfTargetOrg := strings.TrimSpace(getenv("SALESFORCE_SF_ORG"))
	if useSFCLI {
		info, err := p.TestSFCLI(ctx, sfTargetOrg)
		if err != nil {
			return plugins.SyncResult{}, err
		}
		token = info.AccessToken
		instanceURL = strings.TrimRight(strings.TrimSpace(info.InstanceURL), "/")
		if sfTargetOrg == "" {
			if info.Alias != "" {
				sfTargetOrg = info.Alias
			} else {
				sfTargetOrg = info.Username
			}
		}
	} else if strings.TrimSpace(p.BaseURL) != "" {
		instanceURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	}
	if instanceURL == "" {
		return plugins.SyncResult{}, fmt.Errorf("Salesforce authentication returned no instance URL")
	}

	filters := parseFilterList(getenv("SALESFORCE_QUEUE_FILTER"))
	client := p.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}

	type queryPlan struct {
		soql  string
		label string
	}
	var plans []queryPlan
	if len(filters) == 0 {
		plans = []queryPlan{{soql: caseQuery(mode, "")}}
	} else {
		listViews := p.fetchCaseListViews(ctx, client, instanceURL, token, useSFCLI, sfTargetOrg)
		for _, filter := range filters {
			if lvWhere, lvLabel, ok := p.resolveListViewFromCache(ctx, client, instanceURL, token, useSFCLI, sfTargetOrg, listViews, filter); ok {
				plans = append(plans, queryPlan{soql: caseQueryWithWhere(mode, lvWhere), label: lvLabel})
			} else {
				plans = append(plans, queryPlan{soql: caseQuery(mode, filter)})
			}
		}
	}

	seen := make(map[string]struct{})
	items := make([]plugins.Item, 0)
	var matchedViews []string
	for _, plan := range plans {
		if plan.label != "" {
			matchedViews = append(matchedViews, plan.label)
		}
		records, err := p.executeCaseQuery(ctx, client, instanceURL, token, useSFCLI, sfTargetOrg, plan.soql)
		if err != nil {
			return plugins.SyncResult{}, err
		}
		for _, record := range records {
			item := record.item(instanceURL)
			if _, exists := seen[item.ID]; exists {
				continue
			}
			seen[item.ID] = struct{}{}
			items = append(items, item)
		}
	}
	msg := fmt.Sprintf("Synced %d Salesforce cases.", len(items))
	if len(matchedViews) == 1 {
		msg = fmt.Sprintf("Synced %d Salesforce cases from List View %q.", len(items), matchedViews[0])
	} else if len(matchedViews) > 1 {
		msg = fmt.Sprintf("Synced %d Salesforce cases from List Views: %s.", len(items), strings.Join(matchedViews, ", "))
	}
	return plugins.SyncResult{
		Items:        items,
		PruneMissing: mode == plugins.SyncModeFull,
		Message:      msg,
	}, nil
}

func (p *Plugin) executeCaseQuery(ctx context.Context, client *http.Client, instanceURL, token string, useSFCLI bool, sfTargetOrg, query string) ([]caseRecord, error) {
	if useSFCLI && isRedactedToken(token) {
		queryFn := p.SFQueryFunc
		if queryFn == nil {
			queryFn = queryCasesViaSFCLI
		}
		return queryFn(ctx, sfTargetOrg, query)
	}
	if token == "" {
		return nil, fmt.Errorf("Salesforce authentication returned no access token")
	}
	endpoint, err := url.Parse(instanceURL + "/services/data/v60.0/query")
	if err != nil {
		return nil, fmt.Errorf("invalid Salesforce instance URL: %w", err)
	}
	values := endpoint.Query()
	values.Set("q", query)
	endpoint.RawQuery = values.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("create Salesforce query request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request Salesforce cases: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		detail := strings.TrimSpace(string(message))
		if detail == "" {
			detail = http.StatusText(resp.StatusCode)
		}
		if resp.StatusCode == http.StatusUnauthorized {
			return nil, fmt.Errorf("Salesforce authentication failed (401); refresh the access token or reconnect the sf CLI session: %s", detail)
		}
		return nil, fmt.Errorf("Salesforce API returned HTTP %d: %s", resp.StatusCode, detail)
	}
	var result struct {
		Records []caseRecord `json:"records"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode Salesforce cases: %w", err)
	}
	return result.Records, nil
}

func parseFilterList(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if norm := normalizeFilterInput(part); norm != "" {
			out = append(out, norm)
		}
	}
	return out
}

type sfListViewItem struct {
	ID            string `json:"id"`
	DeveloperName string `json:"developerName"`
	Label         string `json:"label"`
}

func (p *Plugin) fetchCaseListViews(ctx context.Context, client *http.Client, instanceURL, token string, useSFCLI bool, targetOrg string) []sfListViewItem {
	path := "/services/data/v60.0/sobjects/Case/listviews"
	var all []sfListViewItem
	for page := 0; page < 5 && path != ""; page++ {
		var resp struct {
			ListViews      []sfListViewItem `json:"listviews"`
			NextRecordsURL string           `json:"nextRecordsUrl"`
		}
		if err := p.fetchSalesforceREST(ctx, client, instanceURL, token, useSFCLI, targetOrg, path, &resp); err != nil {
			return all
		}
		all = append(all, resp.ListViews...)
		path = strings.TrimSpace(resp.NextRecordsURL)
	}
	return all
}

func (p *Plugin) resolveListViewFromCache(ctx context.Context, client *http.Client, instanceURL, token string, useSFCLI bool, targetOrg string, listViews []sfListViewItem, filter string) (string, string, bool) {
	wantKey := normalizeListViewKey(filter)
	if wantKey == "" || len(listViews) == 0 {
		return "", "", false
	}
	var matched *sfListViewItem
	for i := range listViews {
		lv := listViews[i]
		if strings.EqualFold(lv.ID, filter) ||
			normalizeListViewKey(lv.DeveloperName) == wantKey ||
			normalizeListViewKey(lv.Label) == wantKey {
			matched = &lv
			break
		}
	}
	if matched == nil {
		return "", "", false
	}
	var desc struct {
		Query string `json:"query"`
	}
	descPath := "/services/data/v60.0/sobjects/Case/listviews/" + url.PathEscape(matched.ID) + "/describe"
	if err := p.fetchSalesforceREST(ctx, client, instanceURL, token, useSFCLI, targetOrg, descPath, &desc); err != nil {
		return "", "", false
	}
	where := extractWhereClause(desc.Query)
	if where == "" {
		return "", "", false
	}
	label := matched.Label
	if label == "" {
		label = matched.DeveloperName
	}
	return where, label, true
}

func normalizeFilterInput(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(raw), "http://") || strings.HasPrefix(strings.ToLower(raw), "https://") {
		if parsed, err := url.Parse(raw); err == nil {
			if name := strings.TrimSpace(parsed.Query().Get("filterName")); name != "" {
				return name
			}
		}
	}
	return raw
}

func normalizeListViewKey(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.ReplaceAll(s, "_", " ")
	return strings.Join(strings.Fields(s), " ")
}

func extractWhereClause(soql string) string {
	upper := strings.ToUpper(soql)
	whereIdx := strings.Index(upper, " WHERE ")
	if whereIdx < 0 {
		return ""
	}
	clause := soql[whereIdx+len(" WHERE "):]
	clauseUpper := upper[whereIdx+len(" WHERE "):]
	cut := len(clause)
	for _, kw := range []string{" ORDER BY ", " GROUP BY ", " LIMIT ", " OFFSET "} {
		if idx := strings.Index(clauseUpper, kw); idx >= 0 && idx < cut {
			cut = idx
		}
	}
	return strings.TrimSpace(clause[:cut])
}

func caseQueryWithWhere(mode plugins.SyncMode, whereClause string) string {
	query := "SELECT Id, CaseNumber, Subject, Description, Priority, Status, IsEscalated, LastModifiedDate, CreatedDate, Owner.Name FROM Case WHERE (" + whereClause + ")"
	if mode == plugins.SyncModeFast {
		query += " AND (Priority IN ('Critical','High','P1','Urgent') OR IsEscalated = true)"
	}
	return query + " ORDER BY IsEscalated DESC, LastModifiedDate DESC LIMIT " + map[bool]string{true: "50", false: "100"}[mode == plugins.SyncModeFast]
}

func (p *Plugin) fetchSalesforceREST(ctx context.Context, client *http.Client, instanceURL, token string, useSFCLI bool, targetOrg, restPath string, dst any) error {
	if useSFCLI && isRedactedToken(token) {
		args := []string{"api", "request", "rest", restPath}
		if targetOrg != "" {
			args = append(args, "--target-org", targetOrg)
		}
		out, err := runSFCLI(ctx, args...)
		if err != nil {
			return err
		}
		return json.Unmarshal(out, dst)
	}
	if token == "" {
		return fmt.Errorf("missing Salesforce access token")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, instanceURL+restPath, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}



func caseQuery(mode plugins.SyncMode, queueFilter string) string {
	query := "SELECT Id, CaseNumber, Subject, Description, Priority, Status, IsEscalated, LastModifiedDate, CreatedDate, Owner.Name FROM Case WHERE IsClosed = false"
	if mode == plugins.SyncModeFast {
		query += " AND (Priority IN ('Critical','High','P1','Urgent') OR IsEscalated = true)"
	}
	if queueFilter = strings.TrimSpace(queueFilter); queueFilter != "" {
		escapedFilter := strings.ReplaceAll(strings.ReplaceAll(queueFilter, `\`, `\\`), "'", `\'`)
		query += " AND Owner.Name LIKE '%" + escapedFilter + "%'"
	}
	return query + " ORDER BY IsEscalated DESC, LastModifiedDate DESC LIMIT " + map[bool]string{true: "50", false: "100"}[mode == plugins.SyncModeFast]
}

type caseRecord struct {
	ID               string      `json:"Id"`
	CaseNumber       string      `json:"CaseNumber"`
	Subject          string      `json:"Subject"`
	Description      string      `json:"Description"`
	Priority         string      `json:"Priority"`
	Status           string      `json:"Status"`
	IsEscalated      bool        `json:"IsEscalated"`
	LastModifiedDate sfTimestamp `json:"LastModifiedDate"`
	CreatedDate      sfTimestamp `json:"CreatedDate"`
	Owner            struct {
		Name string `json:"Name"`
	} `json:"Owner"`
}

type sfTimestamp time.Time

func (timestamp *sfTimestamp) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if strings.TrimSpace(raw) == "" {
		*timestamp = sfTimestamp(time.Time{})
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		for _, layout := range []string{
			"2006-01-02T15:04:05.999999999-0700",
			"2006-01-02T15:04:05-0700",
		} {
			parsed, err = time.Parse(layout, raw)
			if err == nil {
				break
			}
		}
	}
	if err != nil {
		return fmt.Errorf("parse Salesforce timestamp %q: %w", raw, err)
	}
	*timestamp = sfTimestamp(parsed)
	return nil
}

func (c caseRecord) item(instanceURL string) plugins.Item {
	externalID := strings.TrimSpace(c.CaseNumber)
	if externalID == "" {
		externalID = c.ID
	}
	title := fmt.Sprintf("Case #%s: %s", c.CaseNumber, c.Subject)
	labels := make([]string, 0, 2)
	if c.IsEscalated {
		labels = append(labels, "Escalated")
	}
	if owner := strings.TrimSpace(c.Owner.Name); owner != "" {
		labels = append(labels, owner)
	}
	return plugins.Item{
		ID:              plugins.MakeItemID("salesforce", c.ID),
		PluginID:        "salesforce",
		ExternalID:      externalID,
		Title:           title,
		Summary:         strings.TrimSpace(c.Description),
		URL:             strings.TrimRight(instanceURL, "/") + "/lightning/r/Case/" + url.PathEscape(c.ID) + "/view",
		Author:          c.Owner.Name,
		Kind:            "case",
		Priority:        casePriority(c.Priority, c.IsEscalated),
		Status:          c.Status,
		Labels:          labels,
		TriageState:     plugins.StateActive,
		SourceUpdatedAt: time.Time(c.LastModifiedDate),
		FirstSeenAt:     time.Time(c.CreatedDate),
		LastSyncedAt:    time.Now().UTC(),
	}
}

func casePriority(priority string, escalated bool) plugins.Priority {
	if escalated {
		return plugins.PriorityCritical
	}
	value := strings.ToLower(strings.TrimSpace(priority))
	switch {
	case strings.Contains(value, "critical"), strings.Contains(value, "p1"), strings.Contains(value, "urgent"):
		return plugins.PriorityCritical
	case strings.Contains(value, "high"), strings.Contains(value, "p2"):
		return plugins.PriorityHigh
	case strings.Contains(value, "low"), strings.Contains(value, "p4"):
		return plugins.PriorityLow
	default:
		return plugins.PriorityMedium
	}
}

var _ plugins.Plugin = (*Plugin)(nil)
