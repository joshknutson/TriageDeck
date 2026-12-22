package datadog

import (
	"context"
	"fmt"
	"strings"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

type Plugin struct{}

func New() *Plugin { return &Plugin{} }

func (*Plugin) ID() string          { return "datadog" }
func (*Plugin) DisplayName() string { return "Datadog" }
func (*Plugin) Description() string { return "Triggered infrastructure and application monitors." }
func (*Plugin) Icon() string        { return "DD" }
func (*Plugin) AccentColor() string { return "#632CA6" }
func (*Plugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName:  "Datadog",
		Summary:       "Use an API key and a dedicated application key with read-only monitor access.",
		TokenURL:      "https://app.datadoghq.com/organization-settings/api-keys",
		TokenURLLabel: "Open Datadog API Keys",
		ExtraLinks: []plugins.AuthLink{{
			Label: "Open Datadog Application Keys",
			URL:   "https://app.datadoghq.com/organization-settings/application-keys",
		}},
		Scopes: []string{"API key for authentication", "Application key with monitors read access"},
		Steps: []string{
			"Open Organization Settings and create an API key for TriageDeck.",
			"Create a dedicated application key with only the monitor-read permissions required by your Datadog account.",
			"Set DATADOG_API_KEY and DATADOG_APP_KEY in the environment.",
			"Optionally set DATADOG_SITE for your Datadog site; it defaults to datadoghq.com.",
		},
		EnvKey:           "DATADOG_API_KEY",
		TokenPlaceholder: "dd_api_...",
		AdditionalFields: []plugins.AuthField{
			{EnvKey: "DATADOG_APP_KEY", Label: "Datadog application key", Placeholder: "dd_app_...", Secret: true, Required: true, HelpText: "Create an application key in Organization Settings > Application Keys; use the least privileges available for reading monitors. See https://docs.datadoghq.com/account_management/api-app-keys/."},
			{EnvKey: "DATADOG_SITE", Label: "Datadog site", Placeholder: "datadoghq.com", Required: false, HelpText: "Optional site hostname, for example us3.datadoghq.com; defaults to datadoghq.com."},
		},
	}
}

func (*Plugin) IsConfigured(getenv plugins.EnvLookup) bool {
	if getenv == nil {
		return false
	}
	return strings.TrimSpace(getenv("DATADOG_API_KEY")) != "" && strings.TrimSpace(getenv("DATADOG_APP_KEY")) != ""
}

func (*Plugin) Sync(_ context.Context, _ plugins.SyncMode, _ plugins.PluginConfig, getenv plugins.EnvLookup) (plugins.SyncResult, error) {
	if !(&Plugin{}).IsConfigured(getenv) {
		return plugins.SyncResult{}, fmt.Errorf("Datadog is not configured: set DATADOG_API_KEY and DATADOG_APP_KEY")
	}

	// Phase 2 fast sync will query monitors currently in Alert or Warn state.
	// Full sync will enumerate monitors and reconcile the active alert set.
	return plugins.SyncResult{Items: []plugins.Item{}, Message: "Datadog credentials are configured; live monitor sync is not available in Phase 1."}, nil
}

var _ plugins.Plugin = (*Plugin)(nil)
