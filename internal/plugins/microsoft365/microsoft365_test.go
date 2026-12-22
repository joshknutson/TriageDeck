package microsoft365

import (
	"context"
	"strings"
	"testing"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

func TestAuthSpecAndConfiguration(t *testing.T) {
	p := New()
	spec := p.AuthSpec()
	if p.ID() != "microsoft365" || p.DisplayName() != "Microsoft 365" || p.Icon() != "M365" || p.AccentColor() != "#D83B01" {
		t.Fatal("unexpected Microsoft 365 plugin metadata")
	}
	if p.Description() != "Flagged Outlook emails, Planner/To Do tasks, and Teams @mentions via Microsoft Graph." {
		t.Fatalf("Description = %q", p.Description())
	}
	if spec.ProviderName != "Microsoft 365" || spec.Summary != "Connect via a Microsoft Graph delegated access token (Entra ID app registration or Graph Explorer for quick testing)." ||
		spec.TokenURL != "https://developer.microsoft.com/en-us/graph/graph-explorer" || spec.TokenURLLabel != "Open Microsoft Graph Explorer" ||
		spec.EnvKey != "M365_ACCESS_TOKEN" || spec.TokenPlaceholder != "eyJ0eXAiOiJKV1Qi..." {
		t.Fatalf("unexpected AuthSpec: %+v", spec)
	}
	expectedScopes := []string{"Mail.Read (flagged emails)", "Tasks.Read (To Do / Planner)", "Chat.Read (Teams mentions)", "User.Read"}
	if len(spec.Scopes) != len(expectedScopes) || len(spec.Steps) < 4 || len(spec.ExtraLinks) != 1 ||
		spec.ExtraLinks[0] != (plugins.AuthLink{Label: "Azure Portal App Registrations", URL: "https://portal.azure.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade"}) {
		t.Fatalf("unexpected AuthSpec links, scopes, or steps: %+v", spec)
	}
	for i, scope := range expectedScopes {
		if spec.Scopes[i] != scope {
			t.Errorf("Scopes[%d] = %q; want %q", i, spec.Scopes[i], scope)
		}
	}
	if len(spec.AdditionalFields) != 2 ||
		spec.AdditionalFields[0].EnvKey != "M365_TENANT_ID" || spec.AdditionalFields[0].Placeholder != "common" || spec.AdditionalFields[0].Required ||
		spec.AdditionalFields[1].EnvKey != "M365_CLIENT_ID" || spec.AdditionalFields[1].Placeholder != "00000000-0000-0000-0000-000000000000" || spec.AdditionalFields[1].Required {
		t.Fatalf("unexpected AuthSpec fields: %+v", spec.AdditionalFields)
	}
	if p.IsConfigured(nil) || p.IsConfigured(func(string) string { return " \t" }) {
		t.Fatal("plugin configured without an access token")
	}
	if !p.IsConfigured(func(key string) string {
		if key == "M365_ACCESS_TOKEN" {
			return "token"
		}
		return ""
	}) {
		t.Fatal("plugin should be configured with an access token")
	}
}

func TestSync(t *testing.T) {
	p := New()
	_, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, nil)
	if err == nil || !strings.Contains(err.Error(), "M365_ACCESS_TOKEN") {
		t.Fatalf("expected clear configuration error, got %v", err)
	}
	result, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, func(string) string { return "token" })
	if err != nil {
		t.Fatal(err)
	}
	if result.Items == nil || len(result.Items) != 0 || result.Message == "" {
		t.Fatalf("unexpected stub result: %+v", result)
	}
}
