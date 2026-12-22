package jira

import (
	"context"
	"strings"
	"testing"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

func TestAuthSpecAndConfiguration(t *testing.T) {
	p := New()
	spec := p.AuthSpec()
	if p.ID() != "jira" || p.DisplayName() != "Jira" || p.Icon() != "JR" || p.AccentColor() != "#0052CC" {
		t.Fatal("unexpected Jira plugin metadata")
	}
	if p.Description() != "Assigned sprint issues, blockers, and @mentions from Jira Cloud." {
		t.Fatalf("Description = %q", p.Description())
	}
	if spec.ProviderName != "Jira" || spec.Summary != "Use an Atlassian API token (can share with Confluence) alongside your Atlassian email and site URL." ||
		spec.TokenURL != "https://id.atlassian.com/manage-profile/security/api-tokens" || spec.TokenURLLabel != "Create Atlassian API Token" ||
		spec.EnvKey != "JIRA_API_TOKEN" || spec.TokenPlaceholder != "ATATT3x..." {
		t.Fatalf("unexpected AuthSpec: %+v", spec)
	}
	if len(spec.Scopes) != 2 || spec.Scopes[0] != "read:jira-work" || spec.Scopes[1] != "read:jira-user" || len(spec.Steps) < 3 {
		t.Fatalf("unexpected AuthSpec scopes or steps: %+v", spec)
	}
	if len(spec.AdditionalFields) != 3 {
		t.Fatalf("AdditionalFields = %+v", spec.AdditionalFields)
	}
	expectedFields := []plugins.AuthField{
		{EnvKey: "JIRA_BASE_URL", Placeholder: "https://yourorg.atlassian.net", Required: true},
		{EnvKey: "JIRA_EMAIL", Placeholder: "you@company.com", Required: true},
		{EnvKey: "JIRA_JQL_FILTER", Placeholder: "assignee = currentUser() AND statusCategory != Done", Required: false},
	}
	for i, expected := range expectedFields {
		field := spec.AdditionalFields[i]
		if field.EnvKey != expected.EnvKey || field.Placeholder != expected.Placeholder || field.Required != expected.Required {
			t.Errorf("AdditionalFields[%d] = %+v; want %+v", i, field, expected)
		}
	}

	if p.IsConfigured(nil) || p.IsConfigured(func(string) string { return " " }) {
		t.Fatal("plugin configured without required credentials")
	}
	values := map[string]string{"JIRA_API_TOKEN": "token", "JIRA_BASE_URL": "https://example.atlassian.net", "JIRA_EMAIL": "user@example.com"}
	if !p.IsConfigured(func(key string) string { return values[key] }) {
		t.Fatal("plugin should be configured when all required values are present")
	}
	for key := range values {
		missing := key
		if p.IsConfigured(func(k string) string {
			if k == missing {
				return ""
			}
			return values[k]
		}) {
			t.Errorf("plugin configured without %s", key)
		}
	}
}

func TestSync(t *testing.T) {
	p := New()
	_, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, nil)
	if err == nil || !strings.Contains(err.Error(), "JIRA_API_TOKEN") {
		t.Fatalf("expected clear configuration error, got %v", err)
	}
	result, err := p.Sync(context.Background(), plugins.SyncModeFast, plugins.PluginConfig{}, func(key string) string {
		switch key {
		case "JIRA_API_TOKEN":
			return "token"
		case "JIRA_BASE_URL":
			return "https://example.atlassian.net"
		case "JIRA_EMAIL":
			return "user@example.com"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Items == nil || len(result.Items) != 0 || result.Message == "" {
		t.Fatalf("unexpected stub result: %+v", result)
	}
}
