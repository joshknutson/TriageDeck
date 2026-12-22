package github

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

const defaultBaseURL = "https://api.github.com"

type Plugin struct {
	// BaseURL and HTTPClient can be overridden for enterprise instances and tests.
	BaseURL    string
	HTTPClient *http.Client
}

func New() *Plugin { return &Plugin{} }

func (*Plugin) ID() string          { return "github" }
func (*Plugin) DisplayName() string { return "GitHub" }
func (*Plugin) Description() string {
	return "Pull requests awaiting review and issues assigned to you."
}
func (*Plugin) Icon() string        { return "GH" }
func (*Plugin) AccentColor() string { return "#24292F" }
func (*Plugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName:     "GitHub",
		Summary:          "Create a fine-grained personal access token limited to the repositories you triage.",
		TokenURL:         "https://github.com/settings/personal-access-tokens/new?name=TriageDeck&description=Read-only+token+for+TriageDeck+PR+reviews+and+assigned+issues&pull_requests=read&issues=read",
		TokenURLLabel:    "Create GitHub Fine-Grained Token",
		Scopes:           []string{"Pull requests: Read-only", "Issues: Read-only", "Metadata: Read-only (auto-selected)"},
		Steps:            []string{"Open the pre-filled fine-grained token page (Pull requests & Issues read-only permissions are pre-selected).", "Choose the resource owner and only the repositories to monitor.", "Review the pre-selected read-only permissions (Pull requests, Issues, Metadata).", "Generate the token, copy it once, and set GITHUB_TOKEN.", "Optionally set GITHUB_USERNAME; otherwise TriageDeck discovers your login from /user."},
		EnvKey:           "GITHUB_TOKEN",
		TokenPlaceholder: "github_pat_...",
		AdditionalFields: []plugins.AuthField{{EnvKey: "GITHUB_USERNAME", Label: "GitHub username", Placeholder: "octocat (optional; auto-discovered)", Required: false, HelpText: "When empty, TriageDeck calls GET /user to discover the authenticated login."}},
	}
}

func (*Plugin) IsConfigured(getenv plugins.EnvLookup) bool {
	return getenv != nil && strings.TrimSpace(getenv("GITHUB_TOKEN")) != ""
}

func (p *Plugin) Sync(ctx context.Context, mode plugins.SyncMode, _ plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	if !p.IsConfigured(getenv) {
		return plugins.SyncResult{}, fmt.Errorf("GitHub is not configured: set GITHUB_TOKEN")
	}
	token := strings.TrimSpace(getenv("GITHUB_TOKEN"))
	username := strings.TrimSpace(getenv("GITHUB_USERNAME"))
	if username == "" {
		user, err := p.getUser(ctx, token)
		if err != nil {
			return plugins.SyncResult{}, fmt.Errorf("discover GitHub username: %w", err)
		}
		username = user
	}

	prs, err := p.search(ctx, token, "is:pr is:open review-requested:"+username)
	if err != nil {
		return plugins.SyncResult{}, fmt.Errorf("fetch GitHub review requests: %w", err)
	}
	items := make([]plugins.Item, 0, len(prs))
	for _, issue := range prs {
		items = append(items, issue.item("pr_review"))
	}

	prune := mode == plugins.SyncModeFull
	if prune {
		issues, err := p.search(ctx, token, "is:issue is:open assignee:"+username)
		if err != nil {
			return plugins.SyncResult{}, fmt.Errorf("fetch GitHub assigned issues: %w", err)
		}
		for _, issue := range issues {
			items = append(items, issue.item("issue"))
		}
	}
	return plugins.SyncResult{Items: items, PruneMissing: prune, Message: fmt.Sprintf("Synced %d GitHub items for @%s.", len(items), username)}, nil
}

func (p *Plugin) getUser(ctx context.Context, token string) (string, error) {
	var user struct {
		Login string `json:"login"`
	}
	if err := p.getJSON(ctx, token, "/user", &user); err != nil {
		return "", err
	}
	if strings.TrimSpace(user.Login) == "" {
		return "", fmt.Errorf("GitHub /user response did not include a login")
	}
	return user.Login, nil
}

type searchResponse struct {
	Items []searchIssue `json:"items"`
}

type searchIssue struct {
	ID            int64                  `json:"id"`
	Number        int                    `json:"number"`
	Title         string                 `json:"title"`
	Body          string                 `json:"body"`
	State         string                 `json:"state"`
	HTMLURL       string                 `json:"html_url"`
	RepositoryURL string                 `json:"repository_url"`
	CreatedAt     time.Time              `json:"created_at"`
	UpdatedAt     time.Time              `json:"updated_at"`
	User          struct{ Login string } `json:"user"`
	Labels        []struct {
		Name string `json:"name"`
	} `json:"labels"`
	PullRequest json.RawMessage `json:"pull_request"`
}

func (p *Plugin) search(ctx context.Context, token, query string) ([]searchIssue, error) {
	path := "/search/issues?q=" + url.QueryEscape(query) + "&per_page=100"
	var response searchResponse
	if err := p.getJSON(ctx, token, path, &response); err != nil {
		return nil, err
	}
	return response.Items, nil
}

func (p *Plugin) getJSON(ctx context.Context, token, path string, target any) error {
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if base == "" {
		base = defaultBaseURL
	}
	u, err := url.Parse(base + path)
	if err != nil {
		return fmt.Errorf("invalid GitHub API URL: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fmt.Errorf("create GitHub API request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	client := p.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request GitHub API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		message := strings.TrimSpace(string(body))
		if message == "" {
			message = http.StatusText(resp.StatusCode)
		}
		if resp.StatusCode == http.StatusUnauthorized {
			return fmt.Errorf("GitHub authentication failed (401); check GITHUB_TOKEN and its repository permissions: %s", message)
		}
		if resp.StatusCode == http.StatusForbidden {
			if resp.Header.Get("X-RateLimit-Remaining") == "0" {
				reset := resp.Header.Get("X-RateLimit-Reset")
				if seconds, err := strconv.ParseInt(reset, 10, 64); err == nil {
					return fmt.Errorf("GitHub API rate limit exceeded (403); retry after %s: %s", time.Unix(seconds, 0).UTC().Format(time.RFC3339), message)
				}
				return fmt.Errorf("GitHub API rate limit exceeded (403); retry later: %s", message)
			}
			return fmt.Errorf("GitHub access forbidden (403); check token permissions and organization access: %s", message)
		}
		return fmt.Errorf("GitHub API returned %s: %s", resp.Status, message)
	}
	if err := json.NewDecoder(resp.Body).Decode(target); err != nil {
		return fmt.Errorf("decode GitHub API response: %w", err)
	}
	return nil
}

func (issue searchIssue) item(kind string) plugins.Item {
	externalID := strconv.FormatInt(issue.ID, 10)
	if issue.ID == 0 {
		externalID = strconv.Itoa(issue.Number)
	}
	labels := make([]string, 0, len(issue.Labels)+1)
	repository := repositoryName(issue.RepositoryURL)
	if repository != "" {
		labels = append(labels, repository)
	}
	critical := false
	for _, label := range issue.Labels {
		labels = append(labels, label.Name)
		switch strings.ToLower(label.Name) {
		case "urgent", "p0", "security", "hotfix":
			critical = true
		}
	}
	priority := plugins.PriorityMedium
	if kind == "pr_review" {
		priority = plugins.PriorityHigh
	}
	if critical {
		priority = plugins.PriorityCritical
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
		ID:              plugins.MakeItemID("github", externalID),
		PluginID:        "github",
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
		Metadata:        map[string]string{"repository": repository, "number": strconv.Itoa(issue.Number)},
	}
}

func repositoryName(repositoryURL string) string {
	u, err := url.Parse(repositoryURL)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) >= 3 && parts[0] == "repos" {
		return parts[1] + "/" + parts[2]
	}
	return ""
}

var _ plugins.Plugin = (*Plugin)(nil)
