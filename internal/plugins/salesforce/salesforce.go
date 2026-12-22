package salesforce

import (
	"context"
	"fmt"
	"strings"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

type Plugin struct{}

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
		Summary:       "Connect with an organization access token and your Salesforce instance URL.",
		TokenURL:      "https://login.salesforce.com/lightning/setup/SetupOneHome/home",
		TokenURLLabel: "Open Salesforce Setup",
		Scopes:        []string{"API access (api)", "Refresh token/offline access when supported"},
		Steps: []string{
			"Sign in to your Salesforce organization and open Setup.",
			"Create or select a Connected App / External Client App with API access and an appropriately restricted integration user.",
			"Complete the OAuth authorization flow and obtain an access token; keep the integration user limited to the cases and fields it needs.",
			"Set SALESFORCE_ACCESS_TOKEN and SALESFORCE_INSTANCE_URL (for example, https://yourorg.my.salesforce.com).",
			"Optionally set SALESFORCE_QUEUE_FILTER to restrict queue-owned cases.",
		},
		EnvKey:           "SALESFORCE_ACCESS_TOKEN",
		TokenPlaceholder: "00D...!...",
		AdditionalFields: []plugins.AuthField{
			{EnvKey: "SALESFORCE_INSTANCE_URL", Label: "Salesforce instance URL", Placeholder: "https://yourorg.my.salesforce.com", Required: true, HelpText: "Use the HTTPS My Domain URL for your Salesforce organization."},
			{EnvKey: "SALESFORCE_QUEUE_FILTER", Label: "Queue filter", Placeholder: "Support Tier 1 (optional)", Required: false, HelpText: "Optional queue name or filter used to limit queue-owned cases."},
		},
	}
}

func (*Plugin) IsConfigured(getenv plugins.EnvLookup) bool {
	if getenv == nil {
		return false
	}
	return strings.TrimSpace(getenv("SALESFORCE_ACCESS_TOKEN")) != "" && strings.TrimSpace(getenv("SALESFORCE_INSTANCE_URL")) != ""
}

func (*Plugin) Sync(_ context.Context, _ plugins.SyncMode, _ plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	if !(&Plugin{}).IsConfigured(getenv) {
		return plugins.SyncResult{}, fmt.Errorf("Salesforce is not configured: set SALESFORCE_ACCESS_TOKEN and SALESFORCE_INSTANCE_URL")
	}

	// Phase 2 fast sync will use SOQL for urgent cases:
	// Priority = 'Critical' OR IsEscalated = true.
	// Full sync will query all open cases assigned to the integration user or
	// selected support queue, then reconcile records missing from the result.
	return plugins.SyncResult{Items: []plugins.Item{}, Message: "Salesforce credentials are configured; live case sync is not available in Phase 1."}, nil
}

var _ plugins.Plugin = (*Plugin)(nil)
