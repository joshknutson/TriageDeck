package ado

import (
	"context"
	"fmt"
	"strings"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

type Plugin struct{}

func New() *Plugin { return &Plugin{} }

func (*Plugin) ID() string          { return "ado" }
func (*Plugin) DisplayName() string { return "Azure DevOps" }
func (*Plugin) Description() string { return "Pull requests awaiting review and assigned sprint work." }
func (*Plugin) Icon() string        { return "ADO" }
func (*Plugin) AccentColor() string { return "#0078D4" }
func (*Plugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName:  "Azure DevOps",
		Summary:       "Use a scoped personal access token and your Azure DevOps organization URL.",
		TokenURL:      "https://dev.azure.com/_usersSettings/tokens",
		TokenURLLabel: "Create an Azure DevOps PAT",
		Scopes:        []string{"Code: Read", "Work Items: Read"},
		Steps: []string{
			"Open Personal Access Tokens in your Azure DevOps user settings.",
			"Create a token with Code (Read) and Work Items (Read), limited to the shortest practical lifetime.",
			"Set ADO_PAT and ADO_ORG_URL, for example https://dev.azure.com/your-org.",
			"Optionally set ADO_PROJECT to limit work to a single project.",
		},
		EnvKey:           "ADO_PAT",
		TokenPlaceholder: "ado_pat_...",
		AdditionalFields: []plugins.AuthField{
			{EnvKey: "ADO_ORG_URL", Label: "Organization URL", Placeholder: "https://dev.azure.com/your-org", Required: true, HelpText: "The HTTPS Azure DevOps organization URL."},
			{EnvKey: "ADO_PROJECT", Label: "Project", Placeholder: "MyProject (optional)", Required: false, HelpText: "Optional project name to limit pull requests and work items."},
		},
	}
}

func (*Plugin) IsConfigured(getenv plugins.EnvLookup) bool {
	if getenv == nil {
		return false
	}
	return strings.TrimSpace(getenv("ADO_PAT")) != "" && strings.TrimSpace(getenv("ADO_ORG_URL")) != ""
}

func (*Plugin) Sync(_ context.Context, _ plugins.SyncMode, _ plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	if !(&Plugin{}).IsConfigured(getenv) {
		return plugins.SyncResult{}, fmt.Errorf("Azure DevOps is not configured: set ADO_PAT and ADO_ORG_URL")
	}

	// Phase 2 fast sync will fetch active pull requests where the current user
	// is a reviewer. Full sync will fetch those PRs plus assigned WIQL work items.
	return plugins.SyncResult{Items: []plugins.Item{}, Message: "Azure DevOps credentials are configured; live sync is not available in Phase 1."}, nil
}

var _ plugins.Plugin = (*Plugin)(nil)
