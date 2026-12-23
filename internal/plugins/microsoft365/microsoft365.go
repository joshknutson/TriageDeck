package microsoft365

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

const defaultBaseURL = "https://graph.microsoft.com/v1.0"

type Plugin struct {
	BaseURL     string
	AuthBaseURL string
	HTTPClient  *http.Client
	SaveEnv     func(map[string]string) error
	AzTokenFunc func(context.Context) (string, error)

	signInMu sync.Mutex
	signIn   *signInState
}

func New() *Plugin { return &Plugin{} }

func (*Plugin) ID() string          { return "microsoft365" }
func (*Plugin) DisplayName() string { return "Microsoft 365" }
func (*Plugin) Description() string {
	return "Flagged Outlook emails, Microsoft To Do tasks, and Microsoft Planner tasks via Microsoft Graph."
}
func (*Plugin) Icon() string        { return "M365" }
func (*Plugin) AccentColor() string { return "#D83B01" }
func (*Plugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName:  "Microsoft 365",
		Summary:       "Sign in with Microsoft in one click using delegated Microsoft Graph access. You can also use an existing Azure CLI session; manual tokens and custom Entra app credentials are available under Advanced.",
		TokenURL:      "https://developer.microsoft.com/en-us/graph/graph-explorer",
		TokenURLLabel: "Open Microsoft Graph Explorer",
		ExtraLinks: []plugins.AuthLink{{
			Label: "Azure Portal App Registrations",
			URL:   "https://portal.azure.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade",
		}},
		Scopes: []string{
			"Tasks.Read (To Do, Flagged Emails, Planner)",
			"User.Read",
		},
		Steps: []string{
			"Select Sign in with Microsoft and approve the requested delegated permissions.",
			"Alternatively, sign in with Azure CLI using az login, then select Use Azure CLI.",
			"Use Advanced for a custom Entra app or a manually supplied Microsoft Graph token.",
		},
		EnvKey:           "M365_ACCESS_TOKEN",
		TokenPlaceholder: "eyJ0eXAiOiJKV1Qi...",
		AdditionalFields: []plugins.AuthField{
			{EnvKey: "M365_TENANT_ID", Label: "Microsoft Entra tenant ID", Placeholder: "organizations", Required: false},
			{EnvKey: "M365_CLIENT_ID", Label: "Microsoft Entra application client ID", Placeholder: DefaultPublicClientID, Required: false},
		},
	}
}

func (*Plugin) IsConfigured(getenv plugins.EnvLookup) bool {
	return getenv != nil && (strings.TrimSpace(getenv("M365_ACCESS_TOKEN")) != "" ||
		strings.TrimSpace(getenv("M365_REFRESH_TOKEN")) != "" ||
		strings.EqualFold(strings.TrimSpace(getenv("M365_AUTH_MODE")), "az_cli"))
}

func (p *Plugin) Sync(ctx context.Context, mode plugins.SyncMode, cfg plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	if !p.IsConfigured(getenv) {
		return plugins.SyncResult{}, fmt.Errorf("Microsoft 365 is not configured: sign in with Microsoft, use Azure CLI, or set M365_ACCESS_TOKEN")
	}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	refreshToken := strings.TrimSpace(getenv("M365_REFRESH_TOKEN"))
	token := strings.TrimSpace(getenv("M365_ACCESS_TOKEN"))
	if strings.EqualFold(strings.TrimSpace(getenv("M365_AUTH_MODE")), "az_cli") {
		var err error
		token, err = p.getAzureToken(ctx)
		if err != nil {
			return plugins.SyncResult{}, err
		}
	} else if shouldRefreshToken(token, refreshToken, getenv("M365_TOKEN_EXPIRES_AT"), time.Now()) {
		refreshed, err := p.RefreshAccessToken(ctx, getenv("M365_TENANT_ID"), getenv("M365_CLIENT_ID"), refreshToken)
		if err != nil {
			return plugins.SyncResult{}, fmt.Errorf("refresh Microsoft access token: %w", err)
		}
		refreshed.RefreshToken = firstNonEmpty(refreshed.RefreshToken, refreshToken)
		if err := p.saveTokens(refreshed); err != nil {
			return plugins.SyncResult{}, fmt.Errorf("save refreshed Microsoft tokens: %w", err)
		}
		token, refreshToken = refreshed.AccessToken, refreshed.RefreshToken
	}
	auth := &graphAuth{
		token: token, refreshToken: refreshToken,
		tenantID: getenv("M365_TENANT_ID"), clientID: getenv("M365_CLIENT_ID"),
	}
	includeTodo := settingBool(cfg, "include_todo", true)
	includePlanner := settingBool(cfg, "include_planner", true)
	now := time.Now()
	items := make([]plugins.Item, 0)
	seen := make(map[string]struct{})
	add := func(item plugins.Item) {
		if _, exists := seen[item.ID]; exists {
			return
		}
		seen[item.ID] = struct{}{}
		items = append(items, item)
	}

	if includeTodo {
		lists, err := p.todoLists(ctx, auth)
		if err != nil {
			return plugins.SyncResult{}, fmt.Errorf("fetch Microsoft To Do lists: %w", err)
		}
		for _, list := range lists {
			tasks, err := p.todoTasks(ctx, auth, list.ID)
			if err != nil {
				return plugins.SyncResult{}, fmt.Errorf("fetch Microsoft To Do tasks for list %q: %w", list.DisplayName, err)
			}
			for _, task := range tasks {
				if strings.EqualFold(task.Status, "completed") {
					continue
				}
				item := task.item(list, now)
				if mode == plugins.SyncModeFast && !fastTodoItem(item, now) {
					continue
				}
				add(item)
			}
		}
	}

	message := ""
	if includePlanner {
		tasks, err := p.plannerTasks(ctx, auth)
		if err != nil {
			var statusErr *httpStatusError
			if !errors.As(err, &statusErr) || (statusErr.status != http.StatusForbidden && statusErr.status != http.StatusNotFound) {
				return plugins.SyncResult{}, fmt.Errorf("fetch Microsoft Planner tasks: %w", err)
			}
			message = "Microsoft Planner is unavailable for this account or tenant; skipped Planner tasks."
		} else {
			for _, task := range tasks {
				if task.PercentComplete >= 100 {
					continue
				}
				item := task.item(now)
				if mode == plugins.SyncModeFast && !fastPlannerItem(item, now) {
					continue
				}
				add(item)
			}
		}
	}

	return plugins.SyncResult{
		Items:        items,
		PruneMissing: mode == plugins.SyncModeFull,
		Message:      message,
	}, nil
}

func settingBool(cfg plugins.PluginConfig, key string, fallback bool) bool {
	if cfg.Settings == nil {
		return fallback
	}
	value, ok := cfg.Settings[key]
	if !ok {
		return fallback
	}
	if b, ok := value.(bool); ok {
		return b
	}
	return fallback
}

func (p *Plugin) todoLists(ctx context.Context, auth *graphAuth) ([]todoList, error) {
	var response graphCollection[todoList]
	if err := p.getJSON(ctx, auth, "/me/todo/lists", &response); err != nil {
		return nil, err
	}
	return response.Value, nil
}

func (p *Plugin) todoTasks(ctx context.Context, auth *graphAuth, listID string) ([]todoTask, error) {
	path := "/me/todo/lists/" + url.PathEscape(listID) + "/tasks?$filter=status%20ne%20%27completed%27"
	var response graphCollection[todoTask]
	if err := p.getJSON(ctx, auth, path, &response); err != nil {
		return nil, err
	}
	return response.Value, nil
}

func (p *Plugin) plannerTasks(ctx context.Context, auth *graphAuth) ([]plannerTask, error) {
	var response graphCollection[plannerTask]
	if err := p.getJSON(ctx, auth, "/me/planner/tasks", &response); err != nil {
		return nil, err
	}
	return response.Value, nil
}

func (p *Plugin) getJSON(ctx context.Context, auth *graphAuth, path string, target any) error {
	return p.getJSONAttempt(ctx, auth, path, target, false)
}

func (p *Plugin) getJSONAttempt(ctx context.Context, auth *graphAuth, path string, target any, retried401 bool) error {
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if base == "" {
		base = defaultBaseURL
	}
	u, err := url.Parse(base + path)
	if err != nil {
		return fmt.Errorf("invalid Microsoft Graph API URL: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fmt.Errorf("create Microsoft Graph API request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+auth.token)
	req.Header.Set("Accept", "application/json")
	client := p.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request Microsoft Graph API: %w", err)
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
			resp.Body.Close()
			if auth.refreshToken != "" && !retried401 {
				refreshed, err := p.RefreshAccessToken(ctx, auth.tenantID, auth.clientID, auth.refreshToken)
				if err != nil {
					return fmt.Errorf("refresh Microsoft access token after Graph 401: %w", err)
				}
				refreshed.RefreshToken = firstNonEmpty(refreshed.RefreshToken, auth.refreshToken)
				if err := p.saveTokens(refreshed); err != nil {
					return fmt.Errorf("save refreshed Microsoft tokens: %w", err)
				}
				auth.token, auth.refreshToken = refreshed.AccessToken, refreshed.RefreshToken
				return p.getJSONAttempt(ctx, auth, path, target, true)
			}
			if scopes := decodeJWTScopes(auth.token); scopes != "" && !strings.Contains(strings.ToLower(scopes), "tasks.read") {
				return &httpStatusError{
					status:  resp.StatusCode,
					message: fmt.Sprintf("Microsoft Graph rejected the token (401): token is missing Tasks.Read scope (token scopes: %s) — use Sign in with Microsoft instead of Azure CLI for Microsoft 365", scopes),
				}
			}
			return &httpStatusError{status: resp.StatusCode, message: fmt.Sprintf("Microsoft Graph authentication failed (401); M365_ACCESS_TOKEN is expired or invalid: %s", message)}
		case http.StatusForbidden:
			if strings.Contains(path, "/me/todo/") || strings.HasPrefix(path, "/me/todo/") {
				return &httpStatusError{status: resp.StatusCode, message: fmt.Sprintf("Microsoft Graph To Do access forbidden (403); grant the Tasks.Read permission: %s", message)}
			}
		}
		return &httpStatusError{status: resp.StatusCode, message: fmt.Sprintf("Microsoft Graph API returned %s: %s", resp.Status, message)}
	}
	if err := json.NewDecoder(resp.Body).Decode(target); err != nil {
		return fmt.Errorf("decode Microsoft Graph API response: %w", err)
	}
	return nil
}

type graphAuth struct {
	token        string
	refreshToken string
	tenantID     string
	clientID     string
}

func (p *Plugin) saveTokens(token TokenResponse) error {
	if p.SaveEnv == nil {
		return nil
	}
	refreshToken := strings.TrimSpace(token.RefreshToken)
	expiry := token.ExpiresAt
	if expiry.IsZero() {
		expiry = time.Now().Add(time.Duration(token.ExpiresIn) * time.Second)
	}
	values := map[string]string{
		"M365_ACCESS_TOKEN":     token.AccessToken,
		"M365_TOKEN_EXPIRES_AT": expiry.UTC().Format(time.RFC3339),
	}
	if refreshToken != "" {
		values["M365_REFRESH_TOKEN"] = refreshToken
	}
	return p.SaveEnv(values)
}

func (p *Plugin) getAzureToken(ctx context.Context) (string, error) {
	getToken := p.AzTokenFunc
	if getToken == nil {
		getToken = defaultAzToken
	}
	token, err := getToken(ctx)
	if err != nil {
		if errors.Is(err, execErrNotFound) {
			return "", fmt.Errorf("Azure CLI is not installed or not on PATH; install Azure CLI and run 'az login'")
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return "", fmt.Errorf("Azure CLI token request timed out; run 'az login' and try again")
		}
		return "", fmt.Errorf("could not get a Microsoft Graph token from Azure CLI; run 'az login' and try again")
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", fmt.Errorf("Azure CLI returned no Microsoft Graph token; run 'az login' and try again")
	}
	return token, nil
}

func (p *Plugin) TestAzCLI(ctx context.Context) (string, error) {
	return p.getAzureToken(ctx)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

type httpStatusError struct {
	status  int
	message string
}

func (e *httpStatusError) Error() string { return e.message }

type graphCollection[T any] struct {
	Value []T `json:"value"`
}

type todoList struct {
	ID                string `json:"id"`
	DisplayName       string `json:"displayName"`
	WellknownListName string `json:"wellknownListName"`
}

type todoTask struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	Importance string `json:"importance"`
	Body       struct {
		Content string `json:"content"`
	} `json:"body"`
	DueDateTime struct {
		DateTime string `json:"dateTime"`
		TimeZone string `json:"timeZone"`
	} `json:"dueDateTime"`
	LastModifiedDateTime string `json:"lastModifiedDateTime"`
	CreatedDateTime      string `json:"createdDateTime"`
	LinkedResources      []struct {
		WebURL          string `json:"webUrl"`
		ApplicationName string `json:"applicationName"`
		DisplayName     string `json:"displayName"`
	} `json:"linkedResources"`
}

func (task todoTask) item(list todoList, now time.Time) plugins.Item {
	flagged := list.WellknownListName == "flaggedEmails"
	kind := "todo"
	labels := make([]string, 0, 1)
	var itemURL string
	if flagged {
		kind = "flagged_email"
		labels = append(labels, "Flagged Email")
		itemURL = "https://to-do.office.com/tasks/flagged"
	} else {
		if list.DisplayName != "" {
			labels = append(labels, list.DisplayName)
		}
		itemURL = "https://to-do.office.com/tasks/id/" + url.PathEscape(task.ID) + "/details"
	}
	for _, resource := range task.LinkedResources {
		if strings.TrimSpace(resource.WebURL) != "" {
			itemURL = resource.WebURL
			break
		}
	}

	dueAt := parseGraphDateTime(task.DueDateTime.DateTime)
	priority := plugins.PriorityMedium
	switch strings.ToLower(task.Importance) {
	case "high":
		priority = plugins.PriorityHigh
	case "low":
		priority = plugins.PriorityLow
	}
	if (dueAt != nil && dueAt.Before(now)) || urgentTitle(task.Title) {
		priority = plugins.PriorityCritical
	}

	updatedAt := parseGraphDateTime(task.LastModifiedDateTime)
	createdAt := parseGraphDateTime(task.CreatedDateTime)
	if updatedAt == nil {
		updatedAt = createdAt
	}
	if updatedAt == nil {
		updatedAt = timePointer(now)
	}
	if createdAt == nil {
		createdAt = updatedAt
	}
	return plugins.Item{
		ID:              plugins.MakeItemID("microsoft365", task.ID),
		PluginID:        "microsoft365",
		ExternalID:      task.ID,
		Title:           task.Title,
		Summary:         strings.TrimSpace(task.Body.Content),
		URL:             itemURL,
		Kind:            kind,
		Priority:        priority,
		Status:          task.Status,
		Labels:          labels,
		TriageState:     plugins.StateActive,
		DueAt:           dueAt,
		SourceUpdatedAt: *updatedAt,
		FirstSeenAt:     *createdAt,
		LastSyncedAt:    now,
	}
}

type plannerTask struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	PercentComplete int    `json:"percentComplete"`
	Priority        int    `json:"priority"`
	DueDateTime     string `json:"dueDateTime"`
	CreatedDateTime string `json:"createdDateTime"`
}

func (task plannerTask) item(now time.Time) plugins.Item {
	priority := plugins.PriorityLow
	switch {
	case task.Priority <= 1:
		priority = plugins.PriorityCritical
	case task.Priority <= 3:
		priority = plugins.PriorityHigh
	case task.Priority <= 6:
		priority = plugins.PriorityMedium
	}
	createdAt := parseGraphDateTime(task.CreatedDateTime)
	if createdAt == nil {
		createdAt = timePointer(now)
	}
	return plugins.Item{
		ID:              plugins.MakeItemID("microsoft365", task.ID),
		PluginID:        "microsoft365",
		ExternalID:      task.ID,
		Title:           task.Title,
		URL:             "https://tasks.office.com/Home/Task/" + url.PathEscape(task.ID),
		Kind:            "planner_task",
		Priority:        priority,
		Status:          "open",
		Labels:          []string{"Planner"},
		TriageState:     plugins.StateActive,
		DueAt:           parseGraphDateTime(task.DueDateTime),
		SourceUpdatedAt: *createdAt,
		FirstSeenAt:     *createdAt,
		LastSyncedAt:    now,
	}
}

func parseGraphDateTime(value string) *time.Time {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	layouts := []string{
		"2006-01-02T15:04:05.0000000",
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
	}
	for _, layout := range layouts {
		parsed, err := time.Parse(layout, value)
		if err == nil {
			return &parsed
		}
	}
	return nil
}

func urgentTitle(title string) bool {
	title = strings.ToLower(title)
	for _, marker := range []string{"p1", "p0", "urgent", "sev1"} {
		if strings.Contains(title, marker) {
			return true
		}
	}
	return false
}

func fastTodoItem(item plugins.Item, now time.Time) bool {
	return item.Kind == "flagged_email" ||
		item.Priority == plugins.PriorityCritical ||
		item.Priority == plugins.PriorityHigh ||
		dueWithin(item.DueAt, now, 48*time.Hour)
}

func fastPlannerItem(item plugins.Item, now time.Time) bool {
	return item.Priority == plugins.PriorityCritical ||
		item.Priority == plugins.PriorityHigh ||
		dueWithin(item.DueAt, now, 48*time.Hour)
}

func dueWithin(dueAt *time.Time, now time.Time, window time.Duration) bool {
	return dueAt != nil && !dueAt.Before(now) && !dueAt.After(now.Add(window))
}

func timePointer(t time.Time) *time.Time { return &t }

var _ plugins.Plugin = (*Plugin)(nil)
