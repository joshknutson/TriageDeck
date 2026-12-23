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
			{EnvKey: "SALESFORCE_QUEUE_FILTER", Label: "Queue filter", Placeholder: "Support Tier 1 (optional)", Required: false, HelpText: "Optional queue name or filter used to limit cases by owner."},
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

	query := caseQuery(mode, getenv("SALESFORCE_QUEUE_FILTER"))
	var records []caseRecord
	if useSFCLI && isRedactedToken(token) {
		queryFn := p.SFQueryFunc
		if queryFn == nil {
			queryFn = queryCasesViaSFCLI
		}
		var err error
		records, err = queryFn(ctx, sfTargetOrg, query)
		if err != nil {
			return plugins.SyncResult{}, err
		}
	} else {
		if token == "" {
			return plugins.SyncResult{}, fmt.Errorf("Salesforce authentication returned no access token")
		}
		endpoint, err := url.Parse(instanceURL + "/services/data/v60.0/query")
		if err != nil {
			return plugins.SyncResult{}, fmt.Errorf("invalid Salesforce instance URL: %w", err)
		}
		values := endpoint.Query()
		values.Set("q", query)
		endpoint.RawQuery = values.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
		if err != nil {
			return plugins.SyncResult{}, fmt.Errorf("create Salesforce query request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")
		client := p.HTTPClient
		if client == nil {
			client = http.DefaultClient
		}
		resp, err := client.Do(req)
		if err != nil {
			return plugins.SyncResult{}, fmt.Errorf("request Salesforce cases: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			detail := strings.TrimSpace(string(message))
			if detail == "" {
				detail = http.StatusText(resp.StatusCode)
			}
			if resp.StatusCode == http.StatusUnauthorized {
				return plugins.SyncResult{}, fmt.Errorf("Salesforce authentication failed (401); refresh the access token or reconnect the sf CLI session: %s", detail)
			}
			return plugins.SyncResult{}, fmt.Errorf("Salesforce API returned HTTP %d: %s", resp.StatusCode, detail)
		}
		var result struct {
			Records []caseRecord `json:"records"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			return plugins.SyncResult{}, fmt.Errorf("decode Salesforce cases: %w", err)
		}
		records = result.Records
	}
	items := make([]plugins.Item, 0, len(records))
	for _, record := range records {
		items = append(items, record.item(instanceURL))
	}
	return plugins.SyncResult{
		Items:        items,
		PruneMissing: mode == plugins.SyncModeFull,
		Message:      fmt.Sprintf("Synced %d Salesforce cases.", len(items)),
	}, nil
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
