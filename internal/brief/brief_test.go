package brief

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/joshknutson/TriageDeck/internal/clidetect"
	"github.com/joshknutson/TriageDeck/internal/config"
	"github.com/joshknutson/TriageDeck/internal/plugins"
	"github.com/joshknutson/TriageDeck/internal/store"
)

type fakeRunner struct {
	calls    int
	provider string
	prompt   string
	response string
	err      error
}

func (f *fakeRunner) Run(_ context.Context, provider, prompt string) (string, error) {
	f.calls++
	f.provider = provider
	f.prompt = prompt
	return f.response, f.err
}

func openTestEnvAndStore(t *testing.T) (*store.Store, *config.EnvStore) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	envPath := filepath.Join(t.TempDir(), ".env")
	env, err := config.NewEnvStore(envPath)
	if err != nil {
		t.Fatalf("open env store: %v", err)
	}
	return st, env
}

func TestLoadConfigDefaultsAndValues(t *testing.T) {
	def := LoadConfig(nil)
	if def.Enabled || def.Provider != "auto" || def.AutoInterval != "manual" || !def.OnlyIfChanged || !def.UrgentInterrupt {
		t.Fatalf("unexpected defaults: %+v", def)
	}
	vals := map[string]string{
		EnvEnabled:         "true",
		EnvProvider:        "opencode",
		EnvAutoInterval:    "30m",
		EnvOnlyIfChanged:   "false",
		EnvUrgentInterrupt: "0",
	}
	got := LoadConfig(func(k string) string { return vals[k] })
	if !got.Enabled || got.Provider != "opencode" || got.AutoInterval != "30m" || got.OnlyIfChanged || got.UrgentInterrupt {
		t.Fatalf("unexpected parsed config: %+v", got)
	}
}

func TestPickProvider(t *testing.T) {
	if _, err := PickProvider("auto", clidetect.DetectedCLIs{}); err == nil {
		t.Fatal("expected error when no CLI available")
	}
	got, err := PickProvider("auto", clidetect.DetectedCLIs{Copilot: true, OpenCode: true, AGY: true})
	if err != nil || got != "copilot" {
		t.Fatalf("auto PickProvider = (%q, %v), want (copilot, nil)", got, err)
	}
	got, err = PickProvider("agy", clidetect.DetectedCLIs{Copilot: true, AGY: true})
	if err != nil || got != "agy" {
		t.Fatalf("explicit PickProvider = (%q, %v), want (agy, nil)", got, err)
	}
	if _, err := PickProvider("claude", clidetect.DetectedCLIs{AGY: true}); err == nil {
		t.Fatal("expected error when preferred CLI is unavailable")
	}
}

func TestParseResponse(t *testing.T) {
	items := map[string]plugins.Item{
		"sf:1": {ID: "sf:1", PluginID: "salesforce", Title: "Client outage"},
		"gh:2": {ID: "gh:2", PluginID: "github", Title: "Tiny typo PR"},
	}

	raw := "Here is your brief:\n```json\n" + `{
		"summary": "One outage needs immediate attention.",
		"urgent": [{"id": "sf:1", "reason": "Prod down"}, {"id": "ghost:9", "reason": "hallucinated"}],
		"easy_wins": [{"id": "gh:2", "reason": "One-line PR"}],
		"slipping": []
	}` + "\n```"

	b, err := ParseResponse(raw, items)
	if err != nil {
		t.Fatalf("ParseResponse error: %v", err)
	}
	if b.Summary != "One outage needs immediate attention." {
		t.Fatalf("summary = %q", b.Summary)
	}
	if len(b.Urgent) != 1 || b.Urgent[0].ID != "sf:1" || b.Urgent[0].Source != "salesforce" || b.Urgent[0].Title != "Client outage" {
		t.Fatalf("unexpected urgent items: %+v", b.Urgent)
	}
	if len(b.EasyWins) != 1 || b.EasyWins[0].ID != "gh:2" {
		t.Fatalf("unexpected easy wins: %+v", b.EasyWins)
	}

	plain, err := ParseResponse("Just plain text summary", items)
	if err != nil || plain.Summary != "Just plain text summary" || len(plain.Urgent) != 0 {
		t.Fatalf("unexpected plain fallback: %+v, err=%v", plain, err)
	}
}

func TestServiceGenerateCacheAndUrgentInterrupt(t *testing.T) {
	ctx := context.Background()
	st, env := openTestEnvAndStore(t)
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

	runner := &fakeRunner{response: `{"summary":"Initial brief","urgent":[{"id":"salesforce:1","reason":"High priority case"}],"easy_wins":[],"slipping":[]}`}
	svc := NewService(st, env, func() clidetect.DetectedCLIs { return clidetect.DetectedCLIs{OpenCode: true} }, runner, nil)
	svc.nowFunc = func() time.Time { return now }

	if err := svc.SaveConfig(Config{Enabled: true, Provider: "auto", AutoInterval: "30m", OnlyIfChanged: true, UrgentInterrupt: true}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	if _, err := st.UpsertItems(ctx, "salesforce", []plugins.Item{
		{ID: "salesforce:1", PluginID: "salesforce", ExternalID: "1", Title: "Case 1", Priority: plugins.PriorityHigh, Status: "open", SourceUpdatedAt: now},
	}, false); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}

	b1, err := svc.Generate(ctx, false)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if runner.calls != 1 || b1.Provider != "opencode" || len(b1.Urgent) != 1 {
		t.Fatalf("unexpected first brief: calls=%d brief=%+v", runner.calls, b1)
	}

	// Same items hash should skip regeneration when force=false.
	if _, err := svc.Generate(ctx, false); err != nil {
		t.Fatalf("cached Generate: %v", err)
	}
	if runner.calls != 1 {
		t.Fatalf("expected cache hit with calls=1, got %d", runner.calls)
	}

	// Add a new CRITICAL item and trigger OnSyncComplete -> urgent interrupt fires early.
	now = now.Add(2 * time.Minute)
	if _, err := st.UpsertItems(ctx, "salesforce", []plugins.Item{
		{ID: "salesforce:2", PluginID: "salesforce", ExternalID: "2", Title: "Client down", Priority: plugins.PriorityCritical, Status: "open", SourceUpdatedAt: now},
	}, false); err != nil {
		t.Fatalf("UpsertItems 2: %v", err)
	}
	runner.response = `{"summary":"Client down outage!","urgent":[{"id":"salesforce:2","reason":"New critical outage"}],"easy_wins":[],"slipping":[]}`

	svc.OnSyncComplete(ctx, "salesforce", plugins.SyncModeFast)
	if runner.calls != 2 {
		t.Fatalf("expected urgent interrupt to run, calls=%d", runner.calls)
	}
	status, err := svc.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !status.UrgentAlert || status.UrgentAlertCount != 1 {
		t.Fatalf("expected urgent alert count=1, got %+v", status)
	}
	if !strings.Contains(runner.prompt, "Client down") {
		t.Fatalf("expected prompt to include new critical item")
	}

	if err := svc.AckAlert(ctx); err != nil {
		t.Fatalf("AckAlert: %v", err)
	}
	status, err = svc.Status(ctx)
	if err != nil || status.UrgentAlert {
		t.Fatalf("expected alert cleared, got %+v err=%v", status, err)
	}
}

func TestBuildCLIEnvStripsConflictingTokensForCopilot(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"GITHUB_TOKEN=ghp_readonly",
		"gh_token=gho_other",
		"COPILOT_GITHUB_TOKEN=ghp_copilot",
		"ANTHROPIC_API_KEY=sk-ant",
	}

	gotCopilot := buildCLIEnv("copilot", base)
	wantCopilot := []string{
		"PATH=/usr/bin",
		"COPILOT_GITHUB_TOKEN=ghp_copilot",
		"ANTHROPIC_API_KEY=sk-ant",
	}
	if !slices.Equal(gotCopilot, wantCopilot) {
		t.Fatalf("copilot env = %v, want %v", gotCopilot, wantCopilot)
	}

	gotClaude := buildCLIEnv("claude", base)
	if !slices.Equal(gotClaude, base) {
		t.Fatalf("claude env = %v, want unchanged %v", gotClaude, base)
	}
}

func TestFormatCLIErrorIncludesStdoutAndStderr(t *testing.T) {
	baseErr := errors.New("exit status 1")

	got := formatCLIError("claude", "⚠ warning on stderr\n", "Invalid API key · Fix external API key\n", baseErr)
	want := "claude CLI failed: ⚠ warning on stderr\nInvalid API key · Fix external API key"
	if got.Error() != want {
		t.Fatalf("got %q, want %q", got.Error(), want)
	}

	gotStdoutOnly := formatCLIError("claude", "", "Invalid API key", baseErr)
	if gotStdoutOnly.Error() != "claude CLI failed: Invalid API key" {
		t.Fatalf("got %q", gotStdoutOnly.Error())
	}

	gotFallback := formatCLIError("claude", "  ", "", baseErr)
	if gotFallback.Error() != "claude CLI failed: exit status 1" {
		t.Fatalf("got %q", gotFallback.Error())
	}
}
