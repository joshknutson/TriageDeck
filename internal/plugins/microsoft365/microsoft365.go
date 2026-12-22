package microsoft365

import (
	"context"
	"fmt"
	"strings"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

type Plugin struct{}

func New() *Plugin { return &Plugin{} }

func (*Plugin) ID() string          { return "microsoft365" }
func (*Plugin) DisplayName() string { return "Microsoft 365" }
func (*Plugin) Description() string {
	return "Flagged Outlook emails, Planner/To Do tasks, and Teams @mentions via Microsoft Graph."
}
func (*Plugin) Icon() string        { return "M365" }
func (*Plugin) AccentColor() string { return "#D83B01" }
func (*Plugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName:  "Microsoft 365",
		Summary:       "Connect via a Microsoft Graph delegated access token (Entra ID app registration or Graph Explorer for quick testing).",
		TokenURL:      "https://developer.microsoft.com/en-us/graph/graph-explorer",
		TokenURLLabel: "Open Microsoft Graph Explorer",
		ExtraLinks: []plugins.AuthLink{{
			Label: "Azure Portal App Registrations",
			URL:   "https://portal.azure.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade",
		}},
		Scopes: []string{"Mail.Read (flagged emails)", "Tasks.Read (To Do / Planner)", "Chat.Read (Teams mentions)", "User.Read"},
		Steps: []string{
			"Use Microsoft Graph Explorer for quick testing, or register an application in Microsoft Entra ID.",
			"Grant the delegated read scopes for mail, tasks, chats, and user profile access, then sign in and consent.",
			"Copy the delegated access token and set M365_ACCESS_TOKEN.",
			"Optionally set M365_TENANT_ID and M365_CLIENT_ID for Phase 2 PKCE token refresh.",
		},
		EnvKey:           "M365_ACCESS_TOKEN",
		TokenPlaceholder: "eyJ0eXAiOiJKV1Qi...",
		AdditionalFields: []plugins.AuthField{
			{EnvKey: "M365_TENANT_ID", Label: "Microsoft Entra tenant ID", Placeholder: "common", Required: false},
			{EnvKey: "M365_CLIENT_ID", Label: "Microsoft Entra application client ID", Placeholder: "00000000-0000-0000-0000-000000000000", Required: false},
		},
	}
}

func (*Plugin) IsConfigured(getenv plugins.EnvLookup) bool {
	return getenv != nil && strings.TrimSpace(getenv("M365_ACCESS_TOKEN")) != ""
}

func (p *Plugin) Sync(_ context.Context, _ plugins.SyncMode, _ plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	if !p.IsConfigured(getenv) {
		return plugins.SyncResult{}, fmt.Errorf("Microsoft 365 is not configured: set M365_ACCESS_TOKEN")
	}

	// Phase 2 fast sync will query recent Teams mentions and high-importance flagged mail.
	// Full sync will reconcile flagged emails and Planner/To Do tasks, including due dates.
	return plugins.SyncResult{
		Items:   []plugins.Item{},
		Message: "Microsoft 365 credentials are configured; live Microsoft Graph sync is not available in Phase 1.",
	}, nil
}

var _ plugins.Plugin = (*Plugin)(nil)
