package forgejo

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

type Plugin struct {
	// BaseURL and HTTPClient can be overridden for self-hosted instances and tests.
	BaseURL    string
	HTTPClient *http.Client
}

func New() *Plugin { return &Plugin{} }

func (*Plugin) ID() string          { return "forgejo" }
func (*Plugin) DisplayName() string { return "Forgejo" }
func (*Plugin) Description() string {
	return "Self-hosted Forgejo / Gitea pull requests awaiting review and assigned issues."
}
func (*Plugin) Icon() string        { return "FJ" }
func (*Plugin) AccentColor() string { return "#FB923C" }
func (*Plugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName:  "Forgejo",
		Summary:       "Create a read-only personal access token on your Forgejo or Gitea instance (replace codeberg.org with your instance URL).",
		TokenURL:      "https://codeberg.org/user/settings/applications",
		TokenURLLabel: "Open Forgejo Token Settings (example)",
		Scopes:        []string{"read:issue", "read:repository", "read:user"},
		Steps: []string{
			"Set FORGEJO_BASE_URL to your Forgejo or Gitea instance URL, for example https://git.example.com.",
			"Open Settings -> Applications on that instance and generate a read-only personal access token.",
			"Set FORGEJO_TOKEN to the generated token and keep it secret.",
			"Optionally set FORGEJO_USERNAME; when empty, TriageDeck discovers your login from /api/v1/user.",
		},
		EnvKey:           "FORGEJO_TOKEN",
		TokenPlaceholder: "fjo_...",
		AdditionalFields: []plugins.AuthField{
			{EnvKey: "FORGEJO_BASE_URL", Label: "Forgejo instance URL", Placeholder: "https://codeberg.org", Required: true},
			{EnvKey: "FORGEJO_USERNAME", Label: "Forgejo username", Placeholder: "auto-discovered via /api/v1/user", Required: false, HelpText: "When empty, TriageDeck discovers the authenticated login from GET /api/v1/user."},
		},
	}
}

func (*Plugin) IsConfigured(getenv plugins.EnvLookup) bool {
	if getenv == nil {
		return false
	}
	return strings.TrimSpace(getenv("FORGEJO_TOKEN")) != "" &&
		strings.TrimSpace(getenv("FORGEJO_BASE_URL")) != ""
}

func (p *Plugin) Sync(ctx context.Context, mode plugins.SyncMode, _ plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	if !p.IsConfigured(getenv) {
		return plugins.SyncResult{}, fmt.Errorf("Forgejo is not configured: set FORGEJO_TOKEN and FORGEJO_BASE_URL")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if baseURL == "" {
		baseURL = strings.TrimRight(strings.TrimSpace(getenv("FORGEJO_BASE_URL")), "/")
	}
	if baseURL == "" {
		return plugins.SyncResult{}, fmt.Errorf("Forgejo is not configured: set FORGEJO_BASE_URL")
	}
	token := strings.TrimSpace(getenv("FORGEJO_TOKEN"))
	username := strings.TrimSpace(getenv("FORGEJO_USERNAME"))
	if username == "" {
		user, err := p.getUser(ctx, baseURL, token)
		if err != nil {
			return plugins.SyncResult{}, fmt.Errorf("discover Forgejo username: %w", err)
		}
		username = user
	}

	items := make([]plugins.Item, 0)
	seen := make(map[string]int)
	addItem := func(item plugins.Item) {
		if idx, exists := seen[item.ExternalID]; exists {
			if item.Priority.Weight() > items[idx].Priority.Weight() {
				items[idx] = item
			}
			return
		}
		seen[item.ExternalID] = len(items)
		items = append(items, item)
	}

	prs, err := p.search(ctx, baseURL, token, url.Values{
		"state":            {"open"},
		"type":             {"pulls"},
		"review_requested": {"true"},
	})
	if err != nil {
		return plugins.SyncResult{}, fmt.Errorf("fetch Forgejo review requests: %w", err)
	}
	for _, issue := range prs {
		addItem(issue.item("pr_review"))
	}

	openPRs, err := p.search(ctx, baseURL, token, url.Values{
		"state": {"open"},
		"type":  {"pulls"},
		"limit": {"50"},
	})
	if err != nil {
		return plugins.SyncResult{}, fmt.Errorf("fetch Forgejo open pull requests: %w", err)
	}
	for _, issue := range openPRs {
		kind := "pr"
		login := strings.ToLower(strings.TrimSpace(issue.User.Login))
		if strings.Contains(login, "renovate") || strings.Contains(login, "dependabot") {
			kind = "dependabot_pr"
		}
		addItem(issue.item(kind))
	}

	prune := mode == plugins.SyncModeFull
	if prune {
		issues, err := p.search(ctx, baseURL, token, url.Values{
			"state":    {"open"},
			"type":     {"issues"},
			"assigned": {"true"},
		})
		if err != nil {
			return plugins.SyncResult{}, fmt.Errorf("fetch Forgejo assigned issues: %w", err)
		}
		for _, issue := range issues {
			addItem(issue.item("issue"))
		}

		openIssues, err := p.search(ctx, baseURL, token, url.Values{
			"state": {"open"},
			"type":  {"issues"},
			"limit": {"50"},
		})
		if err != nil {
			return plugins.SyncResult{}, fmt.Errorf("fetch Forgejo open issues: %w", err)
		}
		for _, issue := range openIssues {
			addItem(issue.item("issue"))
		}
	}
	return plugins.SyncResult{
		Items:        items,
		PruneMissing: prune,
		Message:      fmt.Sprintf("Synced %d Forgejo items for @%s.", len(items), username),
	}, nil
}

func (p *Plugin) getUser(ctx context.Context, baseURL, token string) (string, error) {
	var user struct {
		Login string `json:"login"`
	}
	if err := p.getJSON(ctx, baseURL, token, "/api/v1/user", nil, &user); err != nil {
		return "", err
	}
	if strings.TrimSpace(user.Login) == "" {
		return "", fmt.Errorf("Forgejo /api/v1/user response did not include a login")
	}
	return user.Login, nil
}

func (p *Plugin) search(ctx context.Context, baseURL, token string, query url.Values) ([]searchIssue, error) {
	var issues []searchIssue
	if err := p.getJSON(ctx, baseURL, token, "/api/v1/repos/issues/search", query, &issues); err != nil {
		return nil, err
	}
	return issues, nil
}

func (p *Plugin) getJSON(ctx context.Context, baseURL, token, path string, query url.Values, target any) error {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return fmt.Errorf("Forgejo base URL is empty")
	}
	u, err := url.Parse(base + path)
	if err != nil {
		return fmt.Errorf("invalid Forgejo API URL: %w", err)
	}
	if query != nil {
		u.RawQuery = query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fmt.Errorf("create Forgejo API request: %w", err)
	}
	req.Header.Set("Authorization", "token "+token)
	req.Header.Set("Accept", "application/json")
	client := p.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request Forgejo API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		message := strings.TrimSpace(string(body))
		if message == "" {
			message = http.StatusText(resp.StatusCode)
		}
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			return fmt.Errorf("Forgejo authentication failed (401); check FORGEJO_TOKEN: %s", message)
		case http.StatusForbidden:
			return fmt.Errorf("Forgejo access forbidden (403); check token permissions and account access: %s", message)
		default:
			return fmt.Errorf("Forgejo API returned %s: %s", resp.Status, message)
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(target); err != nil {
		return fmt.Errorf("decode Forgejo API response: %w", err)
	}
	return nil
}

type searchIssue struct {
	ID        int64     `json:"id"`
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	State     string    `json:"state"`
	HTMLURL   string    `json:"html_url"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	User      struct {
		Login string `json:"login"`
	} `json:"user"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

func (issue searchIssue) item(kind string) plugins.Item {
	externalID := strconv.FormatInt(issue.ID, 10)
	if issue.ID == 0 {
		externalID = strconv.Itoa(issue.Number)
	}
	labels := make([]string, 0, len(issue.Labels)+1)
	if issue.Repository.FullName != "" {
		labels = append(labels, issue.Repository.FullName)
	}
	priority := plugins.PriorityMedium
	if kind == "pr_review" {
		priority = plugins.PriorityHigh
	}
	for _, label := range issue.Labels {
		labels = append(labels, label.Name)
		switch strings.ToLower(label.Name) {
		case "urgent", "p0", "security", "hotfix":
			priority = plugins.PriorityCritical
		}
	}
	updated := issue.UpdatedAt
	if updated.IsZero() {
		updated = issue.CreatedAt
	}
	firstSeen := issue.CreatedAt
	if firstSeen.IsZero() {
		firstSeen = updated
	}
	return plugins.Item{
		ID:              plugins.MakeItemID("forgejo", externalID),
		PluginID:        "forgejo",
		ExternalID:      externalID,
		Title:           issue.Title,
		Summary:         strings.TrimSpace(issue.Body),
		URL:             issue.HTMLURL,
		Author:          issue.User.Login,
		Kind:            kind,
		Priority:        priority,
		Status:          issue.State,
		Labels:          labels,
		TriageState:     plugins.StateActive,
		SourceUpdatedAt: updated,
		FirstSeenAt:     firstSeen,
		LastSyncedAt:    time.Now().UTC(),
		Metadata:        map[string]string{"repository": issue.Repository.FullName, "number": strconv.Itoa(issue.Number)},
	}
}

var _ plugins.Plugin = (*Plugin)(nil)
