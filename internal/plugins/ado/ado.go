package ado

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

type Plugin struct {
	// BaseURL and HTTPClient can be overridden for tests.
	BaseURL     string
	HTTPClient  *http.Client
	AzTokenFunc func(context.Context) (string, error)
}

func New() *Plugin { return &Plugin{} }

func (*Plugin) ID() string          { return "ado" }
func (*Plugin) DisplayName() string { return "Azure DevOps" }
func (*Plugin) Description() string { return "Pull requests awaiting review and assigned work items." }
func (*Plugin) Icon() string        { return "ADO" }
func (*Plugin) AccentColor() string { return "#0078D4" }
func (*Plugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName:  "Azure DevOps",
		Summary:       "Use a scoped personal access token to sync pull requests and assigned work items.",
		TokenURL:      "https://dev.azure.com/_usersSettings/tokens",
		TokenURLLabel: "Create an Azure DevOps PAT",
		Scopes:        []string{"Code: Read", "Work Items: Read"},
		Steps: []string{
			"Open Personal Access Tokens in your Azure DevOps user settings.",
			"Create a token with Code (Read) and Work Items (Read), limited to the shortest practical lifetime.",
			"Set ADO_PAT and ADO_ORG_URL, for example https://dev.azure.com/your-org.",
			"Optionally set ADO_PROJECT to limit pull requests and work items to a single project.",
		},
		EnvKey:           "ADO_PAT",
		TokenPlaceholder: "ado_pat_...",
		AdditionalFields: []plugins.AuthField{
			{EnvKey: "ADO_ORG_URL", Label: "Organization URL", Placeholder: "https://dev.azure.com/your-org", Required: true, HelpText: "The HTTPS Azure DevOps organization URL."},
			{EnvKey: "ADO_PROJECT", Label: "Project(s)", Placeholder: "MyProject, Platform (comma-separated, optional)", Required: false, Pickable: true, HelpText: "Optional comma-separated project names to limit pull requests and work items."},
			{EnvKey: "ADO_EXCLUDE_STATES", Label: "Exclude work item states", Placeholder: "Done, Closed, Resolved, Removed, Released, Completed, Deployed, Cancelled", Required: false, Pickable: true, HelpText: "Comma-separated states to exclude from Work Items sync (replaces defaults when set)."},
			{EnvKey: "ADO_INCLUDE_STATES", Label: "Only include work item states", Placeholder: "Active, In Progress, New (optional)", Required: false, Pickable: true, HelpText: "Optional comma-separated states; when set, only work items in these states are synced."},
		},
	}
}

func (*Plugin) IsConfigured(getenv plugins.EnvLookup) bool {
	return getenv != nil && strings.TrimSpace(getenv("ADO_ORG_URL")) != "" &&
		(strings.TrimSpace(getenv("ADO_PAT")) != "" || strings.EqualFold(strings.TrimSpace(getenv("ADO_AUTH_MODE")), "az_cli"))
}

func (p *Plugin) resolveConnection(ctx context.Context, getenv plugins.EnvLookup) (string, authCredential, error) {
	if !p.IsConfigured(getenv) {
		return "", authCredential{}, fmt.Errorf("Azure DevOps is not configured: set ADO_ORG_URL and ADO_PAT or use ADO_AUTH_MODE=az_cli")
	}
	credential := authCredential{token: strings.TrimSpace(getenv("ADO_PAT"))}
	if strings.EqualFold(strings.TrimSpace(getenv("ADO_AUTH_MODE")), "az_cli") {
		var err error
		credential.token, err = p.TestAzCLI(ctx)
		if err != nil {
			return "", authCredential{}, err
		}
		credential.bearer = true
	}
	orgURL := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if orgURL == "" {
		orgURL = strings.TrimRight(strings.TrimSpace(getenv("ADO_ORG_URL")), "/")
	}
	if orgURL == "" {
		return "", authCredential{}, fmt.Errorf("Azure DevOps is not configured: set ADO_ORG_URL")
	}
	return orgURL, credential, nil
}

func (p *Plugin) ListFieldOptions(ctx context.Context, envKey string, getenv plugins.EnvLookup) ([]plugins.FieldOption, error) {
	switch envKey {
	case "ADO_PROJECT":
		orgURL, credential, err := p.resolveConnection(ctx, getenv)
		if err != nil {
			return nil, fmt.Errorf("connect Azure DevOps first to browse projects: %w", err)
		}
		var resp struct {
			Value []struct {
				Name  string `json:"name"`
				State string `json:"state"`
			} `json:"value"`
		}
		if err := p.requestJSON(ctx, http.MethodGet, orgURL, "/_apis/projects", url.Values{"api-version": {"7.1"}, "$top": {"200"}}, credential, nil, &resp); err != nil {
			return nil, err
		}
		options := make([]plugins.FieldOption, 0, len(resp.Value))
		for _, proj := range resp.Value {
			if name := strings.TrimSpace(proj.Name); name != "" {
				options = append(options, plugins.FieldOption{Value: name, Label: name})
			}
		}
		return options, nil

	case "ADO_EXCLUDE_STATES", "ADO_INCLUDE_STATES":
		seen := make(map[string]struct{})
		options := make([]plugins.FieldOption, 0, 16)
		addState := func(state, hint string) {
			state = strings.TrimSpace(state)
			if state == "" {
				return
			}
			key := strings.ToLower(state)
			if _, ok := seen[key]; ok {
				return
			}
			seen[key] = struct{}{}
			options = append(options, plugins.FieldOption{Value: state, Label: state, Hint: hint})
		}
		if orgURL, credential, err := p.resolveConnection(ctx, getenv); err == nil {
			// Discover actual states on the user's assigned work items
			queryBody, _ := json.Marshal(struct {
				Query string `json:"query"`
			}{Query: "SELECT [System.Id] FROM WorkItems WHERE [System.AssignedTo] = @Me ORDER BY [System.ChangedDate] DESC"})
			var wiql wiqlResponse
			if err := p.requestJSON(ctx, http.MethodPost, orgURL, "/_apis/wit/wiql", url.Values{"api-version": {"7.1"}}, credential, queryBody, &wiql); err == nil && len(wiql.WorkItems) > 0 {
				ids := make([]string, 0, min(len(wiql.WorkItems), 100))
				for _, ref := range wiql.WorkItems {
					if ref.ID != 0 {
						ids = append(ids, strconv.FormatInt(ref.ID, 10))
						if len(ids) == 100 {
							break
						}
					}
				}
				if len(ids) > 0 {
					var batch workItemBatchResponse
					if err := p.requestJSON(ctx, http.MethodGet, orgURL, "/_apis/wit/workitems", url.Values{
						"ids":         {strings.Join(ids, ",")},
						"fields":      {"System.State"},
						"api-version": {"7.1"},
					}, credential, nil, &batch); err == nil {
						for _, wi := range batch.Value {
							if st, ok := wi.Fields["System.State"].(string); ok {
								addState(st, "in your items")
							}
						}
					}
				}
			}
		}
		for _, st := range []string{"New", "Active", "In Progress", "In Review", "Ready for QA", "Blocked"} {
			addState(st, "active")
		}
		for _, st := range defaultExcludedStates {
			addState(st, "closed/done")
		}
		return options, nil
	}
	return nil, nil
}

func (p *Plugin) Sync(ctx context.Context, mode plugins.SyncMode, _ plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	if !p.IsConfigured(getenv) {
		return plugins.SyncResult{}, fmt.Errorf("Azure DevOps is not configured: set ADO_ORG_URL and ADO_PAT or use ADO_AUTH_MODE=az_cli")
	}
	token := strings.TrimSpace(getenv("ADO_PAT"))
	credential := authCredential{token: token}
	if strings.EqualFold(strings.TrimSpace(getenv("ADO_AUTH_MODE")), "az_cli") {
		var err error
		credential.token, err = p.TestAzCLI(ctx)
		if err != nil {
			return plugins.SyncResult{}, err
		}
		credential.bearer = true
	}
	orgURL := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if orgURL == "" {
		orgURL = strings.TrimRight(strings.TrimSpace(getenv("ADO_ORG_URL")), "/")
	}
	if orgURL == "" {
		return plugins.SyncResult{}, fmt.Errorf("Azure DevOps is not configured: set ADO_ORG_URL")
	}
	projects := parseStateList(getenv("ADO_PROJECT"))

	user, err := p.authenticatedUser(ctx, orgURL, credential)
	if err != nil {
		return plugins.SyncResult{}, fmt.Errorf("discover Azure DevOps user: %w", err)
	}

	itemsByID := make(map[string]plugins.Item)
	itemOrder := make([]string, 0)
	addItem := func(item plugins.Item) {
		if existing, ok := itemsByID[item.ID]; ok {
			if item.Priority.Weight() > existing.Priority.Weight() {
				itemsByID[item.ID] = item
			}
			return
		}
		itemsByID[item.ID] = item
		itemOrder = append(itemOrder, item.ID)
	}
	var notes []string

	prProjects := projects
	if len(prProjects) == 0 {
		prProjects = []string{""}
	}
	prForbidden := false
	for _, proj := range prProjects {
		if prForbidden {
			break
		}
		for _, query := range []struct {
			name string
			key  string
			kind string
		}{
			{name: "review", key: "searchCriteria.reviewerId", kind: "pr_review"},
			{name: "authored", key: "searchCriteria.creatorId", kind: "pr"},
		} {
			prs, err := p.pullRequests(ctx, orgURL, credential, proj, query.key, user.ID)
			if err != nil {
				if isHTTPStatus(err, http.StatusForbidden) {
					notes = append(notes, "pull requests skipped (token lacks Code: Read)")
					prForbidden = true
					break
				}
				return plugins.SyncResult{}, fmt.Errorf("fetch Azure DevOps %s pull requests: %w", query.name, err)
			}
			for _, pr := range prs {
				addItem(pr.item(orgURL, proj, query.kind))
			}
		}
	}

	prune := mode == plugins.SyncModeFull
	if prune {
		excludeStates := parseStateList(getenv("ADO_EXCLUDE_STATES"))
		includeStates := parseStateList(getenv("ADO_INCLUDE_STATES"))
		workItems, err := p.assignedWorkItems(ctx, orgURL, credential, projects, excludeStates, includeStates)
		if err != nil {
			if isHTTPStatus(err, http.StatusForbidden) {
				notes = append(notes, "assigned work items skipped (token lacks Work Items: Read)")
			} else {
				return plugins.SyncResult{}, fmt.Errorf("fetch Azure DevOps assigned work items: %w", err)
			}
		} else {
			for _, workItem := range workItems {
				addItem(workItem.item(orgURL))
			}
		}
	}

	items := make([]plugins.Item, 0, len(itemOrder))
	for _, id := range itemOrder {
		items = append(items, itemsByID[id])
	}
	message := fmt.Sprintf("Synced %d Azure DevOps items for %s.", len(items), user.DisplayName)
	if user.DisplayName == "" {
		message = fmt.Sprintf("Synced %d Azure DevOps items.", len(items))
	}
	if len(notes) > 0 {
		message += " " + strings.Join(notes, "; ") + "."
	}
	return plugins.SyncResult{Items: items, PruneMissing: prune, Message: message}, nil
}

type authenticatedUser struct {
	ID          string `json:"id"`
	DisplayName string `json:"providerDisplayName"`
}

type authCredential struct {
	token  string
	bearer bool
}

func (p *Plugin) authenticatedUser(ctx context.Context, orgURL string, credential authCredential) (authenticatedUser, error) {
	var response struct {
		User authenticatedUser `json:"authenticatedUser"`
	}
	if err := p.requestJSON(ctx, http.MethodGet, orgURL, "/_apis/connectionData", url.Values{"api-version": {"7.1-preview"}}, credential, nil, &response); err != nil {
		return authenticatedUser{}, err
	}
	if strings.TrimSpace(response.User.ID) == "" {
		return authenticatedUser{}, fmt.Errorf("connectionData response did not include authenticatedUser.id")
	}
	return response.User, nil
}

type pullRequestResponse struct {
	Value []pullRequest `json:"value"`
}

type pullRequest struct {
	ID          int64                        `json:"pullRequestId"`
	Title       string                       `json:"title"`
	Description string                       `json:"description"`
	CreatedBy   struct{ DisplayName string } `json:"createdBy"`
	Repository  struct {
		Name    string `json:"name"`
		Project struct {
			Name string `json:"name"`
		} `json:"project"`
	} `json:"repository"`
	Project struct {
		Name string `json:"name"`
	} `json:"project"`
	IsDraft               bool      `json:"isDraft"`
	CreationDate          time.Time `json:"creationDate"`
	LastMergeSourceCommit struct {
		Date      time.Time `json:"date"`
		Committer struct {
			Date time.Time `json:"date"`
		} `json:"committer"`
	} `json:"lastMergeSourceCommit"`
	SourceRefName string `json:"sourceRefName"`
	TargetRefName string `json:"targetRefName"`
	Labels        []struct {
		Name   string `json:"name"`
		Active bool   `json:"active"`
	} `json:"labels"`
}

func (p *Plugin) pullRequests(ctx context.Context, orgURL string, credential authCredential, project, filterKey, userID string) ([]pullRequest, error) {
	path := "/_apis/git/pullrequests"
	if project != "" {
		path = "/" + url.PathEscape(project) + path
	}
	query := url.Values{
		"searchCriteria.status": {"active"},
		filterKey:               {userID},
		"api-version":           {"7.1"},
	}
	var response pullRequestResponse
	if err := p.requestJSON(ctx, http.MethodGet, orgURL, path, query, credential, nil, &response); err != nil {
		return nil, err
	}
	return response.Value, nil
}

func (pr pullRequest) item(orgURL, configuredProject, kind string) plugins.Item {
	project := strings.TrimSpace(pr.Repository.Project.Name)
	if project == "" {
		project = strings.TrimSpace(pr.Project.Name)
	}
	if project == "" {
		project = configuredProject
	}
	repository := pr.Repository.Name
	repoURL := strings.TrimRight(orgURL, "/")
	if project != "" {
		repoURL += "/" + url.PathEscape(project)
	}
	repoURL += "/_git/" + url.PathEscape(repository) + "/pullrequest/" + strconv.FormatInt(pr.ID, 10)

	priority := plugins.PriorityMedium
	if kind == "pr_review" {
		priority = plugins.PriorityHigh
	}
	if pr.IsDraft {
		priority = plugins.PriorityLow
	} else if kind == "pr_review" && containsPriorityKeyword(pr.Title) {
		priority = plugins.PriorityCritical
	}
	labels := make([]string, 0, len(pr.Labels)+1)
	for _, label := range pr.Labels {
		if label.Active && strings.TrimSpace(label.Name) != "" {
			labels = append(labels, strings.TrimSpace(label.Name))
		}
	}
	if pr.IsDraft {
		labels = append(labels, "draft")
	}
	updated := pr.CreationDate
	if !pr.LastMergeSourceCommit.Date.IsZero() {
		updated = pr.LastMergeSourceCommit.Date
	} else if !pr.LastMergeSourceCommit.Committer.Date.IsZero() {
		updated = pr.LastMergeSourceCommit.Committer.Date
	}
	externalID := fmt.Sprintf("pr-%d", pr.ID)
	return plugins.Item{
		ID:              plugins.MakeItemID("ado", externalID),
		PluginID:        "ado",
		ExternalID:      externalID,
		Kind:            kind,
		Title:           fmt.Sprintf("PR #%d: %s", pr.ID, pr.Title),
		Summary:         strings.TrimSpace(pr.Description),
		Author:          pr.CreatedBy.DisplayName,
		URL:             repoURL,
		Status:          map[bool]string{true: "draft", false: "open"}[pr.IsDraft],
		Priority:        priority,
		Labels:          labels,
		TriageState:     plugins.StateActive,
		SourceUpdatedAt: updated,
		FirstSeenAt:     pr.CreationDate,
		LastSyncedAt:    time.Now().UTC(),
		Metadata: map[string]string{
			"repository":    repository,
			"project":       project,
			"source_branch": strings.TrimPrefix(pr.SourceRefName, "refs/heads/"),
			"target_branch": strings.TrimPrefix(pr.TargetRefName, "refs/heads/"),
		},
	}
}

func containsPriorityKeyword(title string) bool {
	title = strings.ToLower(title)
	for _, term := range []string{"hotfix", "p1", "critical"} {
		if strings.Contains(title, term) {
			return true
		}
	}
	return false
}

type wiqlResponse struct {
	WorkItems []struct {
		ID int64 `json:"id"`
	} `json:"workItems"`
}

type workItemBatchResponse struct {
	Value []workItem `json:"value"`
}

type workItem struct {
	ID     int64                        `json:"id"`
	Fields map[string]any               `json:"fields"`
	Links  map[string]map[string]string `json:"_links"`
}

var defaultExcludedStates = []string{
	"Done", "Closed", "Resolved", "Removed",
	"Released", "Completed", "Deployed", "Cancelled", "Canceled", "Rejected",
}

func parseStateList(raw string) []string {
	parts := strings.Split(raw, ",")
	states := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			states = append(states, trimmed)
		}
	}
	return states
}

func formatWIQLStringList(values []string) string {
	quoted := make([]string, 0, len(values))
	for _, v := range values {
		quoted = append(quoted, "'"+strings.ReplaceAll(v, "'", "''")+"'")
	}
	return strings.Join(quoted, ", ")
}

func buildWorkItemsWIQL(projects []string, excludeStates, includeStates []string) string {
	queryText := "SELECT [System.Id] FROM WorkItems WHERE [System.AssignedTo] = @Me"
	if len(includeStates) > 0 {
		queryText += " AND [System.State] IN (" + formatWIQLStringList(includeStates) + ")"
	} else {
		excluded := excludeStates
		if len(excluded) == 0 {
			excluded = defaultExcludedStates
		}
		queryText += " AND [System.State] NOT IN (" + formatWIQLStringList(excluded) + ")"
	}
	if len(projects) == 1 {
		queryText += " AND [System.TeamProject] = '" + strings.ReplaceAll(projects[0], "'", "''") + "'"
	} else if len(projects) > 1 {
		queryText += " AND [System.TeamProject] IN (" + formatWIQLStringList(projects) + ")"
	}
	queryText += " ORDER BY [Microsoft.VSTS.Common.Priority] ASC, [System.ChangedDate] DESC"
	return queryText
}

func (p *Plugin) assignedWorkItems(ctx context.Context, orgURL string, credential authCredential, projects []string, excludeStates, includeStates []string) ([]workItem, error) {
	path := "/_apis/wit/wiql"
	if len(projects) == 1 {
		path = "/" + url.PathEscape(projects[0]) + path
	}
	queryText := buildWorkItemsWIQL(projects, excludeStates, includeStates)
	body, err := json.Marshal(struct {
		Query string `json:"query"`
	}{Query: queryText})
	if err != nil {
		return nil, fmt.Errorf("encode WIQL query: %w", err)
	}
	var wiql wiqlResponse
	if err := p.requestJSON(ctx, http.MethodPost, orgURL, path, url.Values{"api-version": {"7.1"}}, credential, body, &wiql); err != nil {
		return nil, err
	}
	if len(wiql.WorkItems) == 0 {
		return []workItem{}, nil
	}
	ids := make([]string, 0, min(len(wiql.WorkItems), 100))
	for _, ref := range wiql.WorkItems {
		if ref.ID == 0 {
			continue
		}
		ids = append(ids, strconv.FormatInt(ref.ID, 10))
		if len(ids) == 100 {
			break
		}
	}
	if len(ids) == 0 {
		return []workItem{}, nil
	}
	fields := strings.Join([]string{
		"System.Id", "System.Title", "System.Description", "System.State", "System.WorkItemType",
		"System.TeamProject", "System.CreatedBy", "System.ChangedDate", "System.CreatedDate",
		"System.Tags", "Microsoft.VSTS.Common.Priority", "Microsoft.VSTS.Common.Severity",
		"Microsoft.VSTS.Scheduling.TargetDate", "Microsoft.VSTS.Scheduling.DueDate",
	}, ",")
	var response workItemBatchResponse
	err = p.requestJSON(ctx, http.MethodGet, orgURL, "/_apis/wit/workitems", url.Values{
		"ids":         {strings.Join(ids, ",")},
		"fields":      {fields},
		"api-version": {"7.1"},
	}, credential, nil, &response)
	if err != nil {
		return nil, err
	}
	return response.Value, nil
}

var htmlTagPattern = regexp.MustCompile(`<[^>]*>`)

func (wi workItem) item(orgURL string) plugins.Item {
	project := fieldString(wi.Fields, "System.TeamProject")
	workItemType := fieldString(wi.Fields, "System.WorkItemType")
	kind := normalizeKind(workItemType)
	title := fieldString(wi.Fields, "System.Title")
	priority := workItemPriority(
		wi.Fields["Microsoft.VSTS.Common.Priority"],
		fieldString(wi.Fields, "Microsoft.VSTS.Common.Severity"),
	)
	tags := strings.Split(fieldString(wi.Fields, "System.Tags"), ";")
	labels := make([]string, 0, len(tags)+1)
	for _, tag := range tags {
		if tag = strings.TrimSpace(tag); tag != "" {
			labels = append(labels, tag)
		}
	}
	if workItemType != "" {
		labels = append(labels, workItemType)
	}
	changedDate := parseDate(fieldString(wi.Fields, "System.ChangedDate"))
	createdDate := parseDate(fieldString(wi.Fields, "System.CreatedDate"))
	dueAt := parseDate(fieldString(wi.Fields, "Microsoft.VSTS.Scheduling.DueDate"))
	if dueAt == nil {
		dueAt = parseDate(fieldString(wi.Fields, "Microsoft.VSTS.Scheduling.TargetDate"))
	}
	urlValue := wi.Links["html"]["href"]
	if strings.TrimSpace(urlValue) == "" {
		urlValue = strings.TrimRight(orgURL, "/") + "/" + url.PathEscape(project) + "/_workitems/edit/" + strconv.FormatInt(wi.ID, 10)
	}
	externalID := fmt.Sprintf("wi-%d", wi.ID)
	return plugins.Item{
		ID:              plugins.MakeItemID("ado", externalID),
		PluginID:        "ado",
		ExternalID:      externalID,
		Kind:            kind,
		Title:           fmt.Sprintf("#%d: %s", wi.ID, title),
		Summary:         cleanDescription(fieldString(wi.Fields, "System.Description")),
		URL:             urlValue,
		Author:          identityDisplayName(wi.Fields["System.CreatedBy"]),
		Priority:        priority,
		Status:          fieldString(wi.Fields, "System.State"),
		Labels:          labels,
		TriageState:     plugins.StateActive,
		DueAt:           dueAt,
		SourceUpdatedAt: timeValue(changedDate),
		FirstSeenAt:     timeValue(createdDate),
		LastSyncedAt:    time.Now().UTC(),
		Metadata: map[string]string{
			"project":        project,
			"work_item_type": workItemType,
			"state":          fieldString(wi.Fields, "System.State"),
		},
	}
}

func fieldString(fields map[string]any, key string) string {
	switch value := fields[key].(type) {
	case string:
		return value
	case json.Number:
		return value.String()
	default:
		return ""
	}
}

func identityDisplayName(value any) string {
	switch identity := value.(type) {
	case map[string]any:
		if name, ok := identity["displayName"].(string); ok {
			return name
		}
	case string:
		return identity
	}
	return ""
}

func normalizeKind(workItemType string) string {
	kind := strings.ToLower(strings.TrimSpace(workItemType))
	kind = strings.ReplaceAll(kind, " ", "_")
	if kind == "" {
		return "work_item"
	}
	return kind
}

func cleanDescription(description string) string {
	return strings.Join(strings.Fields(html.UnescapeString(htmlTagPattern.ReplaceAllString(description, " "))), " ")
}

func workItemPriority(priority any, severity string) plugins.Priority {
	severity = strings.TrimSpace(severity)
	if strings.HasPrefix(severity, "1") {
		return plugins.PriorityCritical
	}
	n := numericValue(priority)
	switch n {
	case 1:
		return plugins.PriorityCritical
	case 2:
		return plugins.PriorityHigh
	case 3:
		return plugins.PriorityMedium
	case 4:
		return plugins.PriorityLow
	default:
		return plugins.PriorityMedium
	}
}

func numericValue(value any) int {
	switch n := value.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		value, _ := n.Int64()
		return int(value)
	case string:
		value, _ := strconv.Atoi(strings.TrimSpace(n))
		return value
	default:
		return 0
	}
}

func parseDate(value string) *time.Time {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil
	}
	return &parsed
}

func timeValue(value *time.Time) time.Time {
	if value == nil {
		return time.Time{}
	}
	return *value
}

type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("Azure DevOps API returned HTTP %d: %s", e.status, e.message)
}

func isHTTPStatus(err error, status int) bool {
	apiErr, ok := err.(*apiError)
	return ok && apiErr.status == status
}

func (p *Plugin) requestJSON(ctx context.Context, method, baseURL, path string, query url.Values, credential authCredential, body []byte, target any) error {
	endpoint, err := url.Parse(strings.TrimRight(baseURL, "/") + path)
	if err != nil {
		return fmt.Errorf("invalid Azure DevOps API URL: %w", err)
	}
	if query != nil {
		endpoint.RawQuery = query.Encode()
	}
	var requestBody io.Reader
	if body != nil {
		requestBody = strings.NewReader(string(body))
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), requestBody)
	if err != nil {
		return fmt.Errorf("create Azure DevOps API request: %w", err)
	}
	if credential.bearer {
		req.Header.Set("Authorization", "Bearer "+credential.token)
	} else {
		req.SetBasicAuth("", credential.token)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := p.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request Azure DevOps API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		detail := strings.TrimSpace(string(message))
		if detail == "" {
			detail = http.StatusText(resp.StatusCode)
		}
		return &apiError{status: resp.StatusCode, message: detail}
	}
	if err := json.NewDecoder(resp.Body).Decode(target); err != nil {
		return fmt.Errorf("decode Azure DevOps API response: %w", err)
	}
	return nil
}

var _ plugins.Plugin = (*Plugin)(nil)
