package wizard

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joshknutson/TriageDeck/internal/config"
	"github.com/joshknutson/TriageDeck/internal/plugins"
)

type testPlugin struct{}

func (*testPlugin) ID() string          { return "test" }
func (*testPlugin) DisplayName() string { return "Test Provider" }
func (*testPlugin) Description() string { return "Test plugin description." }
func (*testPlugin) Icon() string        { return "T" }
func (*testPlugin) AccentColor() string { return "#000000" }
func (*testPlugin) AuthSpec() plugins.AuthSpec {
	return plugins.AuthSpec{
		ProviderName:     "Test Provider",
		Summary:          "Test guided setup.",
		TokenURL:         "https://example.com/tokens",
		TokenURLLabel:    "Create Test Token",
		Scopes:           []string{"read:test"},
		Steps:            []string{"Open the token page.", "Create a read-only token."},
		EnvKey:           "TEST_TOKEN",
		TokenPlaceholder: "test_...",
		AdditionalFields: []plugins.AuthField{
			{EnvKey: "TEST_REGION", Label: "Region", Placeholder: "us-east-1", Required: true},
		},
	}
}
func (*testPlugin) IsConfigured(getenv plugins.EnvLookup) bool {
	return strings.TrimSpace(getenv("TEST_TOKEN")) != "" &&
		strings.TrimSpace(getenv("TEST_REGION")) != ""
}
func (*testPlugin) Sync(context.Context, plugins.SyncMode, plugins.PluginConfig, plugins.EnvLookup) (plugins.SyncResult, error) {
	return plugins.SyncResult{}, nil
}

func newTempEnv(t *testing.T) (*config.EnvStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	env, err := config.NewEnvStore(path)
	if err != nil {
		t.Fatalf("NewEnvStore() error = %v", err)
	}
	return env, path
}

func TestRunWritesTokensAndAdditionalFields(t *testing.T) {
	env, path := newTempEnv(t)
	reg := plugins.NewRegistry()
	reg.MustRegister(&testPlugin{})

	input := strings.NewReader("new-test-token\nus-west-2\n")
	var output bytes.Buffer
	if err := Run(input, &output, reg, env, []string{"test"}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if got := env.Get("TEST_TOKEN"); got != "new-test-token" {
		t.Fatalf("TEST_TOKEN = %q, want %q", got, "new-test-token")
	}
	if got := env.Get("TEST_REGION"); got != "us-west-2" {
		t.Fatalf("TEST_REGION = %q, want %q", got, "us-west-2")
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(.env) error = %v", err)
	}
	content := string(raw)
	for _, want := range []string{"TEST_TOKEN=new-test-token", "TEST_REGION=us-west-2"} {
		if !strings.Contains(content, want) {
			t.Fatalf(".env content %q does not contain %q", content, want)
		}
	}

	if !strings.Contains(output.String(), "https://example.com/tokens") {
		t.Fatalf("output does not contain direct token link:\n%s", output.String())
	}
	if !strings.Contains(output.String(), "Configured plugins:\n  Test Provider") {
		t.Fatalf("output does not contain configured plugin summary:\n%s", output.String())
	}
}

func TestRunEmptyInputsPreserveExistingValues(t *testing.T) {
	env, path := newTempEnv(t)
	if err := env.SetMany(map[string]string{
		"TEST_TOKEN":  "existing-token",
		"TEST_REGION": "existing-region",
	}); err != nil {
		t.Fatalf("SetMany() error = %v", err)
	}

	reg := plugins.NewRegistry()
	reg.MustRegister(&testPlugin{})

	input := strings.NewReader("\n\n")
	var output bytes.Buffer
	if err := Run(input, &output, reg, env, []string{"test"}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if got := env.Get("TEST_TOKEN"); got != "existing-token" {
		t.Fatalf("TEST_TOKEN = %q, want existing value", got)
	}
	if got := env.Get("TEST_REGION"); got != "existing-region" {
		t.Fatalf("TEST_REGION = %q, want existing value", got)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(.env) error = %v", err)
	}
	content := string(raw)
	for _, want := range []string{"TEST_TOKEN=existing-token", "TEST_REGION=existing-region"} {
		if !strings.Contains(content, want) {
			t.Fatalf(".env content %q does not contain %q", content, want)
		}
	}
	if !strings.Contains(output.String(), "[current: ********]") {
		t.Fatalf("output does not mask existing values:\n%s", output.String())
	}
}
