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
	BaseURL     string
	HTTPClient  *http.Client
	GHTokenFunc func(context.Context) (string, error)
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
		TokenURL:         "https://github.com/settings/personal-access-tokens/new?name=triageDeck_" + time.Now().Format("0106") + "&description=Read-only+token+for+TriageDeck+PR+reviews+and+assigned+issues&pull_requests=read&issues=read",
		TokenURLLabel:    "Create GitHub Fine-Grained Token",
		Scopes:           []string{"Pull requests: Read-only", "Issues: Read-only", "Metadata: Read-only (auto-selected)"},
		Steps:            []string{"Open the pre-filled fine-grained token page (Pull requests & Issues read-only permissions are pre-selected).", "Choose the resource owner and only the repositories to monitor.", "Review the pre-selected read-only permissions (Pull requests, Issues, Metadata). Issues read-only is optional if your organization uses GitHub only for pull requests.", "Generate the token, copy it once, and set GITHUB_TOKEN.", "Optionally set GITHUB_USERNAME; otherwise TriageDeck discovers your login from /user."},
		EnvKey:           "GITHUB_TOKEN",
		TokenPlaceholder: "github_pat_...",
		AdditionalFields: []plugins.AuthField{
			{EnvKey: "GITHUB_USERNAME", Label: "GitHub username", Placeholder: "octocat (optional; auto-discovered)", Required: false, HelpText: "When empty, TriageDeck calls GET /user to discover the authenticated login."},
			{EnvKey: "GITHUB_REPOS", Label: "Repository or Org filter", Placeholder: "org/repo-a, org/repo-b, or my-org (comma-separated, optional)", Required: false, Pickable: true, HelpText: "Optional comma-separated owner/repo or org names to scope GitHub PR and issue searches."},
		},
	}
}

func (*Plugin) IsConfigured(getenv plugins.EnvLookup) bool {
	return getenv != nil && (strings.TrimSpace(getenv("GITHUB_TOKEN")) != "" ||
		strings.EqualFold(strings.TrimSpace(getenv("GITHUB_AUTH_MODE")), "gh_cli"))
}

func (p *Plugin) ListFieldOptions(ctx context.Context, envKey string, getenv plugins.EnvLookup) ([]plugins.FieldOption, error) {
	if envKey != "GITHUB_REPOS" {
		return nil, nil
	}
	if !p.IsConfigured(getenv) {
		return nil, fmt.Errorf("connect GitHub first to browse repositories and organizations")
	}
	token := strings.TrimSpace(getenv("GITHUB_TOKEN"))
	if strings.EqualFold(strings.TrimSpace(getenv("GITHUB_AUTH_MODE")), "gh_cli") {
		var err error
		token, err = p.TestGHCLI(ctx)
		if err != nil {
			return nil, err
		}
	}
	seen := make(map[string]struct{})
	options := make([]plugins.FieldOption, 0, 32)
	addOpt := func(value, hint string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		key := strings.ToLower(value)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		options = append(options, plugins.FieldOption{Value: value, Label: value, Hint: hint})
	}
	var orgs []struct {
		Login string `json:"login"`
	}
	if err := p.getJSON(ctx, token, "/user/orgs?per_page=100", &orgs); err == nil {
		for _, org := range orgs {
			addOpt(org.Login, "org")
		}
	}
	var repos []struct {
		FullName string `json:"full_name"`
	}
	if err := p.getJSON(ctx, token, "/user/repos?per_page=100&sort=pushed", &repos); err != nil {
		if len(options) == 0 {
			return nil, err
		}
	} else {
		for _, repo := range repos {
			addOpt(repo.FullName, "repo")
		}
	}
	return options, nil
}

func (p *Plugin) Sync(ctx context.Context, mode plugins.SyncMode, cfg plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	if !p.IsConfigured(getenv) {
		return plugins.SyncResult{}, fmt.Errorf("GitHub is not configured: set GITHUB_TOKEN or use GITHUB_AUTH_MODE=gh_cli")
	}
	token := strings.TrimSpace(getenv("GITHUB_TOKEN"))
	if strings.EqualFold(strings.TrimSpace(getenv("GITHUB_AUTH_MODE")), "gh_cli") {
		var err error
		token, err = p.TestGHCLI(ctx)
		if err != nil {
			return plugins.SyncResult{}, err
		}
	}
	username := strings.TrimSpace(getenv("GITHUB_USERNAME"))
	if username == "" {
		user, err := p.getUser(ctx, token)
		if err != nil {
			return plugins.SyncResult{}, fmt.Errorf("discover GitHub username: %w", err)
		}
		username = user
	}

	byID := make(map[string]plugins.Item)
	order := make([]string, 0)
	addItem := func(it plugins.Item) {
		if existing, exists := byID[it.ID]; exists {
			if it.Priority.Weight() > existing.Priority.Weight() {
				byID[it.ID] = it
			}
			return
		}
		byID[it.ID] = it
		order = append(order, it.ID)
	}

	scopeQualifier := buildGitHubScopeQualifier(getenv("GITHUB_REPOS"))
	withScope := func(base string) string {
		if scopeQualifier == "" {
			return base
		}
		return base + " " + scopeQualifier
	}

	var notes []string
	if settingBool(cfg, "include_review_requests", true) {
		prs, err := p.search(ctx, token, withScope("is:pr is:open review-requested:"+username))
		if err != nil {
			return plugins.SyncResult{}, fmt.Errorf("fetch GitHub review requests: %w", err)
		}
		for _, issue := range prs {
			addItem(issue.item("pr_review"))
		}
	}

	if settingBool(cfg, "include_authored_prs", true) {
		authoredPRs, err := p.search(ctx, token, withScope("is:pr is:open author:"+username))
		if err != nil {
			if isScopeOrPermissionError(err) {
				notes = append(notes, "authored PRs skipped (token lacks access)")
			} else {
				return plugins.SyncResult{}, fmt.Errorf("fetch GitHub authored PRs: %w", err)
			}
		} else {
			for _, issue := range authoredPRs {
				kind := "pr"
				if isDependabot(issue) {
					kind = "dependabot_pr"
				}
				addItem(issue.item(kind))
			}
		}
	}

	if settingBool(cfg, "include_owned_prs", true) && scopeQualifier == "" {
		ownedPRs, err := p.search(ctx, token, "is:pr is:open user:"+username)
		if err != nil {
			if isScopeOrPermissionError(err) {
				notes = append(notes, "personal repo PRs skipped (token lacks access)")
			} else {
				return plugins.SyncResult{}, fmt.Errorf("fetch GitHub repository PRs: %w", err)
			}
		} else {
			for _, issue := range ownedPRs {
				kind := "pr"
				if isDependabot(issue) {
					kind = "dependabot_pr"
				}
				addItem(issue.item(kind))
			}
		}
	}

	prune := mode == plugins.SyncModeFull
	if prune {
		if settingBool(cfg, "include_assigned_issues", true) {
			issues, err := p.search(ctx, token, withScope("is:issue is:open assignee:"+username))
			if err != nil {
				if isScopeOrPermissionError(err) {
					notes = append(notes, "assigned issues skipped (token lacks issues permission)")
				} else {
					return plugins.SyncResult{}, fmt.Errorf("fetch GitHub assigned issues: %w", err)
				}
			} else {
				for _, issue := range issues {
					addItem(issue.item("issue"))
				}
			}
		}
		if settingBool(cfg, "include_owned_issues", true) && scopeQualifier == "" {
			ownedIssues, err := p.search(ctx, token, "is:issue is:open user:"+username)
			if err != nil {
				if isScopeOrPermissionError(err) {
					notes = append(notes, "personal repo issues skipped (token lacks access)")
				} else {
					return plugins.SyncResult{}, fmt.Errorf("fetch GitHub repository issues: %w", err)
				}
			} else {
				for _, issue := range ownedIssues {
					addItem(issue.item("issue"))
				}
			}
		}
		if settingBool(cfg, "include_notifications", true) {
			notifs, err := p.notifications(ctx, token)
			if err != nil {
				if isPermissionError(err) {
					notes = append(notes, "notifications skipped (token lacks notifications permission)")
				} else {
					return plugins.SyncResult{}, fmt.Errorf("fetch GitHub notifications: %w", err)
				}
			} else {
				for _, n := range notifs {
					addItem(n.item())
				}
			}
		}
	}

	items := make([]plugins.Item, 0, len(order))
	for _, id := range order {
		items = append(items, byID[id])
	}
	msg := fmt.Sprintf("Synced %d GitHub items for @%s.", len(items), username)
	if len(notes) > 0 {
		msg += " (" + strings.Join(notes, "; ") + ")"
	}
	return plugins.SyncResult{Items: items, PruneMissing: prune, Message: msg}, nil
}

func buildGitHubScopeQualifier(raw string) string {
	parts := strings.Split(raw, ",")
	qualifiers := make([]string, 0, len(parts))
	for _, part := range parts {
		entry := strings.TrimSpace(part)
		entry = strings.TrimPrefix(entry, "https://github.com/")
		entry = strings.TrimPrefix(entry, "http://github.com/")
		entry = strings.Trim(entry, "/")
		if entry == "" || strings.ContainsAny(entry, " \t\r\n") {
			continue
		}
		if strings.HasPrefix(entry, "repo:") || strings.HasPrefix(entry, "org:") {
			qualifiers = append(qualifiers, entry)
		} else if strings.Contains(entry, "/") {
			qualifiers = append(qualifiers, "repo:"+entry)
		} else {
			qualifiers = append(qualifiers, "org:"+entry)
		}
	}
	return strings.Join(qualifiers, " ")
}

func settingBool(cfg plugins.PluginConfig, key string, fallback bool) bool {
	if cfg.Settings == nil {
		return fallback
	}
	raw, ok := cfg.Settings[key]
	if !ok || raw == nil {
		return fallback
	}
	if b, ok := raw.(bool); ok {
		return b
	}
	return fallback
}

func isDependabot(issue searchIssue) bool {
	login := strings.ToLower(strings.TrimSpace(issue.User.Login))
	if strings.Contains(login, "dependabot") || strings.Contains(login, "renovate") {
		return true
	}
	for _, l := range issue.Labels {
		if strings.EqualFold(l.Name, "dependencies") {
			return true
		}
	}
	return false
}

func isPermissionError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "403") && !strings.Contains(msg, "rate limit")
}

func isScopeOrPermissionError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "rate limit") {
		return false
	}
	if strings.Contains(msg, "403") {
		return true
	}
	return strings.Contains(msg, "422") ||
		strings.Contains(msg, "cannot be searched") ||
		strings.Contains(msg, "do not have permission to view") ||
		strings.Contains(msg, "validation failed")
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

type notificationThread struct {
	ID        string    `json:"id"`
	Reason    string    `json:"reason"`
	Unread    bool      `json:"unread"`
	UpdatedAt time.Time `json:"updated_at"`
	Subject   struct {
		Title string `json:"title"`
		URL   string `json:"url"`
		Type  string `json:"type"`
	} `json:"subject"`
	Repository struct {
		FullName string `json:"full_name"`
		HTMLURL  string `json:"html_url"`
	} `json:"repository"`
}

func (p *Plugin) notifications(ctx context.Context, token string) ([]notificationThread, error) {
	var threads []notificationThread
	if err := p.getJSON(ctx, token, "/notifications?per_page=50", &threads); err != nil {
		return nil, err
	}
	return threads, nil
}

func (n notificationThread) item() plugins.Item {
	externalID := "notif-" + strings.TrimSpace(n.ID)
	priority := plugins.PriorityMedium
	reason := strings.ToLower(strings.TrimSpace(n.Reason))
	switch reason {
	case "security_alert":
		priority = plugins.PriorityCritical
	case "review_requested", "mention", "assign", "ci_activity":
		priority = plugins.PriorityHigh
	}
	if strings.Contains(strings.ToLower(n.Subject.Title), "dependabot") && reason == "security_alert" {
		priority = plugins.PriorityCritical
	}
	labels := make([]string, 0, 3)
	if n.Repository.FullName != "" {
		labels = append(labels, n.Repository.FullName)
	}
	if n.Reason != "" {
		labels = append(labels, n.Reason)
	}
	if n.Subject.Type != "" {
		labels = append(labels, n.Subject.Type)
	}
	webURL := notificationWebURL(n)
	updated := n.UpdatedAt
	if updated.IsZero() {
		updated = time.Now().UTC()
	}
	return plugins.Item{
		ID:              plugins.MakeItemID("github", externalID),
		PluginID:        "github",
		ExternalID:      externalID,
		Title:           n.Subject.Title,
		Summary:         fmt.Sprintf("GitHub %s notification (%s) in %s", n.Subject.Type, n.Reason, n.Repository.FullName),
		URL:             webURL,
		Author:          n.Repository.FullName,
		Kind:            "notification",
		Priority:        priority,
		Status:          "unread",
		Labels:          labels,
		TriageState:     plugins.StateActive,
		SourceUpdatedAt: updated,
		FirstSeenAt:     updated,
		LastSyncedAt:    time.Now().UTC(),
		Metadata:        map[string]string{"repository": n.Repository.FullName, "reason": n.Reason, "subject_type": n.Subject.Type},
	}
}

func notificationWebURL(n notificationThread) string {
	raw := strings.TrimSpace(n.Subject.URL)
	if strings.HasPrefix(raw, "https://api.github.com/repos/") {
		rest := strings.TrimPrefix(raw, "https://api.github.com/repos/")
		rest = strings.Replace(rest, "/pulls/", "/pull/", 1)
		return "https://github.com/" + rest
	}
	if strings.EqualFold(n.Reason, "security_alert") && n.Repository.HTMLURL != "" {
		return strings.TrimRight(n.Repository.HTMLURL, "/") + "/security/dependabot"
	}
	if n.Repository.HTMLURL != "" {
		return n.Repository.HTMLURL
	}
	return "https://github.com/notifications"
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
	if kind == "dependabot_pr" && strings.Contains(strings.ToLower(issue.Title), "security") {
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
