package confluence

import (
	"context"
	"fmt"
	"strings"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

type Plugin struct{}

func New() *Plugin { return &Plugin{} }

func (*Plugin) ID() string          { return "confluence" }
func (*Plugin) DisplayName() string { return "Confluence" }
func (*Plugin) Description() string { return "Assigned inline tasks and pages that mention you." }
func (*Plugin) Icon() string        { return "CF" }
func (*Plugin) AccentColor() string { return "#2684FF" }
func (*Plugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName:  "Confluence",
		Summary:       "Use an Atlassian API token with your Atlassian account email and Confluence site URL.",
		TokenURL:      "https://id.atlassian.com/manage-profile/security/api-tokens",
		TokenURLLabel: "Create an Atlassian API Token",
		Scopes:        []string{"Confluence content read", "Task and page read access for the connected account"},
		Steps: []string{
			"Create an Atlassian API token from your account security settings.",
			"Use a dedicated Atlassian account with read access only to the Confluence spaces to triage.",
			"Set CONFLUENCE_API_TOKEN, CONFLUENCE_EMAIL, and CONFLUENCE_BASE_URL (for example, https://yourorg.atlassian.net/wiki).",
			"Keep the token secret and rotate it according to your organization's policy.",
		},
		EnvKey:           "CONFLUENCE_API_TOKEN",
		TokenPlaceholder: "ATATT3xFfGF0...",
		AdditionalFields: []plugins.AuthField{
			{EnvKey: "CONFLUENCE_BASE_URL", Label: "Confluence base URL", Placeholder: "https://yourorg.atlassian.net/wiki", Required: true, HelpText: "Use your site's Confluence URL, including /wiki when present."},
			{EnvKey: "CONFLUENCE_EMAIL", Label: "Atlassian account email", Placeholder: "triage@example.com", Required: true, HelpText: "Email address for the account that owns the API token."},
		},
	}
}

func (*Plugin) IsConfigured(getenv plugins.EnvLookup) bool {
	if getenv == nil {
		return false
	}
	return strings.TrimSpace(getenv("CONFLUENCE_API_TOKEN")) != "" &&
		strings.TrimSpace(getenv("CONFLUENCE_BASE_URL")) != "" &&
		strings.TrimSpace(getenv("CONFLUENCE_EMAIL")) != ""
}

func (*Plugin) Sync(_ context.Context, _ plugins.SyncMode, _ plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	if !(&Plugin{}).IsConfigured(getenv) {
		return plugins.SyncResult{}, fmt.Errorf("Confluence is not configured: set CONFLUENCE_API_TOKEN, CONFLUENCE_BASE_URL, and CONFLUENCE_EMAIL")
	}

	// Phase 2 fast sync will check recent pages/comments for @mentions and
	// urgent assigned tasks. Full sync will reconcile all assigned inline tasks.
	return plugins.SyncResult{Items: []plugins.Item{}, Message: "Confluence credentials are configured; live sync is not available in Phase 1."}, nil
}

var _ plugins.Plugin = (*Plugin)(nil)
