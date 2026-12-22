package jira

import (
	"context"
	"fmt"
	"strings"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

type Plugin struct{}

func New() *Plugin { return &Plugin{} }

func (*Plugin) ID() string          { return "jira" }
func (*Plugin) DisplayName() string { return "Jira" }
func (*Plugin) Description() string {
	return "Assigned sprint issues, blockers, and @mentions from Jira Cloud."
}
func (*Plugin) Icon() string        { return "JR" }
func (*Plugin) AccentColor() string { return "#0052CC" }
func (*Plugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName:     "Jira",
		Summary:          "Use an Atlassian API token (can share with Confluence) alongside your Atlassian email and site URL.",
		TokenURL:         "https://id.atlassian.com/manage-profile/security/api-tokens",
		TokenURLLabel:    "Create Atlassian API Token",
		Scopes:           []string{"read:jira-work", "read:jira-user"},
		Steps:            []string{"Create an Atlassian API token in your account security settings.", "Set JIRA_API_TOKEN to the token, JIRA_BASE_URL to your Jira Cloud site URL, and JIRA_EMAIL to the Atlassian account email.", "Optionally set JIRA_JQL_FILTER to narrow the issues TriageDeck will sync.", "Keep the token secret and rotate it according to your organization's policy."},
		EnvKey:           "JIRA_API_TOKEN",
		TokenPlaceholder: "ATATT3x...",
		AdditionalFields: []plugins.AuthField{
			{EnvKey: "JIRA_BASE_URL", Label: "Jira site URL", Placeholder: "https://yourorg.atlassian.net", Required: true},
			{EnvKey: "JIRA_EMAIL", Label: "Atlassian account email", Placeholder: "you@company.com", Required: true},
			{EnvKey: "JIRA_JQL_FILTER", Label: "Jira JQL filter", Placeholder: "assignee = currentUser() AND statusCategory != Done", Required: false},
		},
	}
}

func (*Plugin) IsConfigured(getenv plugins.EnvLookup) bool {
	if getenv == nil {
		return false
	}
	return strings.TrimSpace(getenv("JIRA_API_TOKEN")) != "" &&
		strings.TrimSpace(getenv("JIRA_BASE_URL")) != "" &&
		strings.TrimSpace(getenv("JIRA_EMAIL")) != ""
}

func (p *Plugin) Sync(_ context.Context, _ plugins.SyncMode, _ plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	if !p.IsConfigured(getenv) {
		return plugins.SyncResult{}, fmt.Errorf("Jira is not configured: set JIRA_API_TOKEN, JIRA_BASE_URL, and JIRA_EMAIL")
	}

	// Phase 2 fast sync will use JQL for Highest/High priority issues and recent mentions.
	// Full sync will query all assigned open issues and set PruneMissing: true.
	return plugins.SyncResult{
		Items:   []plugins.Item{},
		Message: "Jira credentials are configured; live issue sync is not available in Phase 1.",
	}, nil
}

var _ plugins.Plugin = (*Plugin)(nil)
