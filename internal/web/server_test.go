package web

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/joshknutson/TriageDeck/internal/clidetect"
	"github.com/joshknutson/TriageDeck/internal/config"
	"github.com/joshknutson/TriageDeck/internal/dispatch"
	"github.com/joshknutson/TriageDeck/internal/loghub"
	"github.com/joshknutson/TriageDeck/internal/plugins"
	adoplugin "github.com/joshknutson/TriageDeck/internal/plugins/ado"
	confluenceplugin "github.com/joshknutson/TriageDeck/internal/plugins/confluence"
	githubplugin "github.com/joshknutson/TriageDeck/internal/plugins/github"
	microsoft365plugin "github.com/joshknutson/TriageDeck/internal/plugins/microsoft365"
	salesforceplugin "github.com/joshknutson/TriageDeck/internal/plugins/salesforce"
	"github.com/joshknutson/TriageDeck/internal/store"
	"github.com/joshknutson/TriageDeck/internal/updater"
)

func testServer(t *testing.T) (*Server, *store.Store, *config.EnvStore) {
	t.Helper()
	cfg := config.Default()
	cfg.DemoMode = true
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	envPath := t.TempDir() + string(os.PathSeparator) + ".env"
	env, err := config.NewEnvStore(envPath)
	if err != nil {
		t.Fatal(err)
	}
	registry := plugins.NewRegistry()
	registry.MustRegister(githubplugin.New())
	logs := loghub.New(250)
	srv, err := NewServer(Dependencies{
		Config: cfg, Env: env, Store: st, Registry: registry,
		Dispatcher: dispatch.NewStubDispatcher(nil), Logs: logs,
	})
	if err != nil {
		t.Fatal(err)
	}
	return srv, st, env
}

func TestPluginLogsJSONAndClear(t *testing.T) {
	srv, _, _ := testServer(t)
	srv.deps.Logs.Record(loghub.Entry{
		PluginID: "github", Level: "INFO", Message: "sync started",
		Attrs: map[string]any{"mode": "fast"},
	})

	rec := performRequest(srv.Handler(), http.MethodGet, "/api/plugins/github/logs", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET logs status = %d: %s", rec.Code, rec.Body.String())
	}

	var response struct {
		PluginID string         `json:"plugin_id"`
		Entries  []loghub.Entry `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.PluginID != "github" || len(response.Entries) != 1 || response.Entries[0].Message != "sync started" {
		t.Fatalf("logs response = %+v", response)
	}

	rec = performRequest(srv.Handler(), http.MethodGet, "/api/plugins/all/logs", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"plugin_id":"all"`) ||
		!strings.Contains(rec.Body.String(), `"message":"sync started"`) {
		t.Fatalf("global logs response = %d: %s", rec.Code, rec.Body.String())
	}
	rec = performRequest(srv.Handler(), http.MethodGet, "/api/plugins/not-registered/logs", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown plugin logs status = %d, want 404", rec.Code)
	}

	rec = performRequest(srv.Handler(), http.MethodDelete, "/api/plugins/github/logs", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE logs status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = performRequest(srv.Handler(), http.MethodGet, "/api/plugins/github/logs", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"entries":[]`) {
		t.Fatalf("logs after clear = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMicrosoft365SignInEndpoints(t *testing.T) {
	srv, _, _ := testServer(t)
	p := microsoft365plugin.New()
	deviceServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/organizations/oauth2/v2.0/devicecode" {
			t.Errorf("unexpected OAuth endpoint: %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"device_code":"test-device","user_code":"ABCD1234","verification_uri":"https://microsoft.com/devicelogin","message":"Use your code","expires_in":300,"interval":60}`)
	}))
	defer deviceServer.Close()
	p.AuthBaseURL, p.HTTPClient = deviceServer.URL, deviceServer.Client()
	srv.deps.Registry.MustRegister(p)

	rec := performRequest(srv.Handler(), http.MethodPost, "/api/plugins/microsoft365/signin", map[string]string{
		"tenant_id": "organizations", "client_id": "custom-client",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST sign-in status=%d body=%s", rec.Code, rec.Body.String())
	}
	var status microsoft365plugin.SignInStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Status != "pending" || status.UserCode != "ABCD1234" ||
		status.VerificationURI != "https://microsoft.com/devicelogin" {
		t.Fatalf("POST sign-in status = %+v", status)
	}

	rec = performRequest(srv.Handler(), http.MethodGet, "/api/plugins/microsoft365/signin", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"pending"`) {
		t.Fatalf("GET sign-in status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = performRequest(srv.Handler(), http.MethodDelete, "/api/plugins/microsoft365/signin", nil)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("DELETE sign-in status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = performRequest(srv.Handler(), http.MethodGet, "/api/plugins/microsoft365/signin", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"idle"`) {
		t.Fatalf("GET after cancellation status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMicrosoft365SignInPersistsTokens(t *testing.T) {
	srv, _, env := testServer(t)
	p := microsoft365plugin.New()
	deviceServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/devicecode") {
			fmt.Fprint(w, `{"device_code":"test-device","user_code":"ABCD1234","verification_uri":"https://microsoft.com/devicelogin","expires_in":30,"interval":1}`)
			return
		}
		fmt.Fprint(w, `{"access_token":"saved-access","refresh_token":"saved-refresh","expires_in":3600}`)
	}))
	defer deviceServer.Close()
	p.AuthBaseURL, p.HTTPClient = deviceServer.URL, deviceServer.Client()
	srv.deps.Registry.MustRegister(p)
	rec := performRequest(srv.Handler(), http.MethodPost, "/api/plugins/microsoft365/signin", map[string]string{
		"tenant_id": "tenant-id", "client_id": "client-id",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST sign-in status=%d body=%s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if p.GetSignInStatus().Status == "complete" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if p.GetSignInStatus().Status != "complete" {
		t.Fatalf("sign-in did not complete: %+v", p.GetSignInStatus())
	}
	for key, want := range map[string]string{
		"M365_ACCESS_TOKEN": "saved-access", "M365_REFRESH_TOKEN": "saved-refresh",
		"M365_TENANT_ID": "tenant-id", "M365_CLIENT_ID": "client-id",
	} {
		if got := env.Get(key); got != want {
			t.Errorf("%s = %q; want %q", key, got, want)
		}
	}
	if env.Get("M365_TOKEN_EXPIRES_AT") == "" {
		t.Error("M365_TOKEN_EXPIRES_AT was not persisted")
	}
}

func TestMicrosoft365AzureCLIEndpoint(t *testing.T) {
	srv, _, env := testServer(t)
	p := microsoft365plugin.New()
	p.AzTokenFunc = func(context.Context) (string, error) { return "test-token", nil }
	srv.deps.Registry.MustRegister(p)
	rec := performRequest(srv.Handler(), http.MethodPost, "/api/plugins/microsoft365/azcli", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"mode":"az_cli"`) ||
		env.Get("M365_AUTH_MODE") != "az_cli" {
		t.Fatalf("POST azcli status=%d body=%s mode=%q", rec.Code, rec.Body.String(), env.Get("M365_AUTH_MODE"))
	}

	p.AzTokenFunc = func(context.Context) (string, error) { return "", errors.New("not signed in") }
	rec = performRequest(srv.Handler(), http.MethodPost, "/api/plugins/microsoft365/azcli", nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "az login") {
		t.Fatalf("POST failed azcli status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMicrosoft365InternalAuthFieldsRemainHidden(t *testing.T) {
	srv, _, env := testServer(t)
	srv.deps.Registry.MustRegister(microsoft365plugin.New())
	secret := "hidden-refresh-secret"
	rec := performRequest(srv.Handler(), http.MethodPost, "/api/plugins/microsoft365/auth", map[string]any{
		"values": map[string]string{
			"M365_REFRESH_TOKEN":    secret,
			"M365_TOKEN_EXPIRES_AT": "2027-01-01T00:00:00Z",
			"M365_AUTH_MODE":        "az_cli",
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST internal auth fields status=%d body=%s", rec.Code, rec.Body.String())
	}
	if env.Get("M365_REFRESH_TOKEN") != secret || env.Get("M365_AUTH_MODE") != "az_cli" {
		t.Fatal("internal Microsoft auth fields were not saved")
	}
	rec = performRequest(srv.Handler(), http.MethodGet, "/api/bootstrap", nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("bootstrap leaked a secret or failed: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"auth_mode":"az_cli"`) ||
		!strings.Contains(rec.Body.String(), `"sso_configured":true`) {
		t.Fatalf("bootstrap did not report Microsoft auth mode: %s", rec.Body.String())
	}
}

func TestPluginLogsSSE(t *testing.T) {
	srv, _, _ := testServer(t)
	srv.deps.Logs.Record(loghub.Entry{PluginID: "github", Level: "INFO", Message: "buffered log"})
	server := httptest.NewServer(srv.Handler())
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/plugins/github/logs?stream=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" ||
		resp.Header.Get("Cache-Control") != "no-cache" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("SSE response status=%d headers=%v", resp.StatusCode, resp.Header)
	}
	scanner := bufio.NewScanner(resp.Body)
	var eventLines []string
	for scanner.Scan() {
		line := scanner.Text()
		if line != "" && !strings.HasPrefix(line, ":") {
			eventLines = append(eventLines, line)
		}
		if strings.HasPrefix(line, "data: ") {
			break
		}
	}
	cancel()
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(eventLines) != 2 || eventLines[0] != "event: log" || !strings.Contains(eventLines[1], `"message":"buffered log"`) {
		t.Fatalf("SSE event = %v", eventLines)
	}
}

func TestPluginLogsPage(t *testing.T) {
	srv, _, _ := testServer(t)
	rec := performRequest(srv.Handler(), http.MethodGet, "/plugins/github/logs", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET logs page status = %d: %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{"<h1>GitHub Logs</h1>", "Live stream connected", "Fast Sync", "Full Sync", "Auto-scroll", "EventSource"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("logs page missing %q", want)
		}
	}
}

func TestBootstrapMarksPhaseOneStubs(t *testing.T) {
	srv, _, _ := testServer(t)
	srv.deps.Registry.MustRegister(adoplugin.New())
	srv.deps.Registry.MustRegister(salesforceplugin.New())
	srv.deps.DetectCLIsFunc = func() clidetect.DetectedCLIs {
		return clidetect.DetectedCLIs{Az: true, SF: true, GH: true}
	}
	rec := performRequest(srv.Handler(), http.MethodGet, "/api/bootstrap", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("bootstrap status = %d: %s", rec.Code, rec.Body.String())
	}
	var response struct {
		DetectedCLIs clidetect.DetectedCLIs `json:"detected_clis"`
		Plugins      []struct {
			ID     string `json:"id"`
			IsStub bool   `json:"is_stub"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	stubs := make(map[string]bool)
	for _, plugin := range response.Plugins {
		stubs[plugin.ID] = plugin.IsStub
	}
	if stubs["ado"] {
		t.Fatal("Azure DevOps metadata is marked as a stub")
	}
	if stubs["salesforce"] {
		t.Fatal("Salesforce metadata is marked as a stub")
	}
	if response.DetectedCLIs != (clidetect.DetectedCLIs{Az: true, SF: true, GH: true}) {
		t.Fatalf("detected CLIs = %+v", response.DetectedCLIs)
	}
}

func TestCLIAuthenticationEndpoints(t *testing.T) {
	srv, _, env := testServer(t)
	sf := salesforceplugin.New()
	sf.SFOrgListFunc = func(context.Context) ([]salesforceplugin.SFOrg, error) {
		return []salesforceplugin.SFOrg{{Alias: "work", Username: "user@example.com", InstanceURL: "https://work.my.salesforce.com", IsDefault: true, Connected: true}}, nil
	}
	sf.SFCLIFunc = func(_ context.Context, target string) (salesforceplugin.SFAuthInfo, error) {
		if target != "work" {
			t.Errorf("Salesforce CLI target = %q", target)
		}
		return salesforceplugin.SFAuthInfo{
			Alias: "work", Username: "user@example.com", InstanceURL: "https://work.my.salesforce.com", AccessToken: "secret-sf-token",
		}, nil
	}
	ado := adoplugin.New()
	ado.AzTokenFunc = func(context.Context) (string, error) { return "secret-az-token", nil }
	registeredGH, _ := srv.deps.Registry.Get("github")
	gh := registeredGH.(*githubplugin.Plugin)
	gh.GHTokenFunc = func(context.Context) (string, error) { return "secret-gh-token", nil }
	srv.deps.Registry.MustRegister(sf)
	srv.deps.Registry.MustRegister(ado)

	orgs := performRequest(srv.Handler(), http.MethodGet, "/api/plugins/salesforce/sforgs", nil)
	if orgs.Code != http.StatusOK || !strings.Contains(orgs.Body.String(), `"alias":"work"`) {
		t.Fatalf("Salesforce org list status=%d body=%s", orgs.Code, orgs.Body.String())
	}
	sfResponse := performRequest(srv.Handler(), http.MethodPost, "/api/plugins/salesforce/sfcli", map[string]string{"target_org": "work"})
	if sfResponse.Code != http.StatusOK || !strings.Contains(sfResponse.Body.String(), `"ok":true`) ||
		strings.Contains(sfResponse.Body.String(), "secret-sf-token") {
		t.Fatalf("Salesforce CLI response status=%d body=%s", sfResponse.Code, sfResponse.Body.String())
	}
	if env.Get("SALESFORCE_AUTH_MODE") != "sf_cli" || env.Get("SALESFORCE_INSTANCE_URL") != "https://work.my.salesforce.com" ||
		env.Get("SALESFORCE_SF_ORG") != "work" {
		t.Fatalf("Salesforce CLI env: mode=%q url=%q org=%q", env.Get("SALESFORCE_AUTH_MODE"), env.Get("SALESFORCE_INSTANCE_URL"), env.Get("SALESFORCE_SF_ORG"))
	}

	missingOrg := performRequest(srv.Handler(), http.MethodPost, "/api/plugins/ado/azcli", nil)
	if missingOrg.Code != http.StatusBadRequest || !strings.Contains(missingOrg.Body.String(), "ADO_ORG_URL") {
		t.Fatalf("ADO missing org status=%d body=%s", missingOrg.Code, missingOrg.Body.String())
	}

	adoResponse := performRequest(srv.Handler(), http.MethodPost, "/api/plugins/ado/azcli", map[string]string{"org_url": "https://dev.azure.com/team"})
	if adoResponse.Code != http.StatusOK || !strings.Contains(adoResponse.Body.String(), `"mode":"az_cli"`) ||
		strings.Contains(adoResponse.Body.String(), "secret-az-token") {
		t.Fatalf("ADO CLI response status=%d body=%s", adoResponse.Code, adoResponse.Body.String())
	}
	if env.Get("ADO_AUTH_MODE") != "az_cli" || env.Get("ADO_ORG_URL") != "https://dev.azure.com/team" {
		t.Fatalf("ADO CLI env mode=%q org=%q", env.Get("ADO_AUTH_MODE"), env.Get("ADO_ORG_URL"))
	}

	ghResponse := performRequest(srv.Handler(), http.MethodPost, "/api/plugins/github/ghcli", nil)
	if ghResponse.Code != http.StatusOK || !strings.Contains(ghResponse.Body.String(), `"mode":"gh_cli"`) ||
		strings.Contains(ghResponse.Body.String(), "secret-gh-token") || env.Get("GITHUB_AUTH_MODE") != "gh_cli" {
		t.Fatalf("GitHub CLI response status=%d body=%s mode=%q", ghResponse.Code, ghResponse.Body.String(), env.Get("GITHUB_AUTH_MODE"))
	}

}

func TestGetUpdatesAndApplyUpdate(t *testing.T) {
	extension := ".tar.gz"
	if runtime.GOOS == "windows" {
		extension = ".zip"
	}
	assetName := "triagedeck_1.2.0_" + runtime.GOOS + "_" + runtime.GOARCH + extension
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v1.2.0",
			"body":     "Release notes",
			"assets": []map[string]string{
				{"name": assetName, "browser_download_url": "https://example.test/archive"},
			},
		})
	}))
	defer releases.Close()

	srv, _, _ := testServer(t)
	srv.deps.Updater = &updater.Checker{
		Repo: "example/triagedeck", CurrentVersion: "1.1.0", APIBaseURL: releases.URL,
		HTTPClient: releases.Client(), CacheTTL: time.Hour,
	}
	rec := performRequest(srv.Handler(), http.MethodGet, "/api/updates?force=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET updates status = %d: %s", rec.Code, rec.Body.String())
	}
	var status updater.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.ReleaseNotes != "Release notes" || !status.UpdateAvailable || !status.CanSelfUpdate {
		t.Fatalf("GET updates status = %+v", status)
	}

	srv.deps.OnApplyUpdate = func(context.Context) (updater.ApplyResult, error) {
		return updater.ApplyResult{
			UpdatedVersion: "v1.2.0", PreviousVersion: "1.1.0",
			ExecutablePath: "/tmp/triagedeck", UpdatedFiles: []string{"/tmp/triagedeck"},
			RestartScheduled: true,
		}, nil
	}
	rec = performRequest(srv.Handler(), http.MethodPost, "/api/updates/apply", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"updated_version":"v1.2.0"`) {
		t.Fatalf("POST apply success = %d: %s", rec.Code, rec.Body.String())
	}

	srv.deps.OnApplyUpdate = func(context.Context) (updater.ApplyResult, error) {
		return updater.ApplyResult{}, updater.ErrNoUpdateAvailable
	}
	rec = performRequest(srv.Handler(), http.MethodPost, "/api/updates/apply", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST apply no update status = %d: %s", rec.Code, rec.Body.String())
	}
	srv.deps.OnApplyUpdate = func(context.Context) (updater.ApplyResult, error) {
		return updater.ApplyResult{}, errors.New("download failed")
	}
	rec = performRequest(srv.Handler(), http.MethodPost, "/api/updates/apply", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("POST apply error status = %d: %s", rec.Code, rec.Body.String())
	}
}

func performRequest(handler http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body == nil {
		reader = bytes.NewReader(nil)
	} else {
		encoded, _ := json.Marshal(body)
		reader = bytes.NewReader(encoded)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestPagesAndBootstrap(t *testing.T) {
	srv, _, _ := testServer(t)
	for _, path := range []string{"/", "/setup", "/api/health", "/api/bootstrap"} {
		rec := performRequest(srv.Handler(), http.MethodGet, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200: %s", path, rec.Code, rec.Body.String())
		}
	}
	rec := performRequest(srv.Handler(), http.MethodGet, "/api/bootstrap", nil)
	var data map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data["demo_mode"] != true {
		t.Fatalf("demo_mode = %v, want true", data["demo_mode"])
	}
	if _, ok := data["plugins"]; !ok {
		t.Fatal("bootstrap missing plugins")
	}
	update, ok := data["update"].(map[string]any)
	if !ok || update["current_version"] != "dev" {
		t.Fatalf("bootstrap update = %v, want dev status", data["update"])
	}
}

func TestUpdateCheckAndBootstrap(t *testing.T) {
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/example/triagedeck/releases/latest" {
			t.Errorf("release request path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v1.2.0","html_url":"https://github.com/example/triagedeck/releases/tag/v1.2.0","name":"Release 1.2.0"}`))
	}))
	defer releases.Close()

	srv, _, _ := testServer(t)
	srv.deps.Updater = &updater.Checker{
		Repo:           "example/triagedeck",
		CurrentVersion: "1.1.0",
		APIBaseURL:     releases.URL,
		HTTPClient:     releases.Client(),
		CacheTTL:       time.Hour,
	}

	rec := performRequest(srv.Handler(), http.MethodPost, "/api/update/check", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("update check status = %d: %s", rec.Code, rec.Body.String())
	}
	var status updater.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.CurrentVersion != "1.1.0" || status.LatestVersion != "v1.2.0" || !status.UpdateAvailable {
		t.Fatalf("update check status = %+v", status)
	}

	rec = performRequest(srv.Handler(), http.MethodGet, "/api/bootstrap", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("bootstrap status = %d: %s", rec.Code, rec.Body.String())
	}
	var data struct {
		Update updater.Status `json:"update"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if !data.Update.UpdateAvailable || data.Update.ReleaseURL != "https://github.com/example/triagedeck/releases/tag/v1.2.0" {
		t.Fatalf("bootstrap update = %+v", data.Update)
	}
}

func TestItemsTriageAndDispatch(t *testing.T) {
	srv, st, _ := testServer(t)
	now := time.Now().UTC()
	item := plugins.Item{
		ID: "github:test-1", PluginID: "github", ExternalID: "test-1",
		Title: "Test item", Summary: "Test summary", URL: "https://example.com",
		Author: "tester", Kind: "issue", Priority: plugins.PriorityCritical,
		Status: "open", TriageState: plugins.StateActive,
		SourceUpdatedAt: now, FirstSeenAt: now, LastSyncedAt: now,
	}
	if _, err := st.UpsertItems(context.Background(), "github", []plugins.Item{item}, false); err != nil {
		t.Fatal(err)
	}

	rec := performRequest(srv.Handler(), http.MethodGet, "/api/items", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("items status = %d: %s", rec.Code, rec.Body.String())
	}

	rec = performRequest(srv.Handler(), http.MethodPost, "/api/items/github:test-1/triage", map[string]any{
		"state": "snoozed", "snooze_minutes": 30,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("snooze status = %d: %s", rec.Code, rec.Body.String())
	}
	got, err := st.GetItem(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TriageState != plugins.StateSnoozed || got.SnoozedUntil == nil {
		t.Fatalf("item not snoozed: state=%q until=%v", got.TriageState, got.SnoozedUntil)
	}

	rec = performRequest(srv.Handler(), http.MethodPost, "/api/items/github:test-1/triage", map[string]any{
		"state": "dismissed",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("dismiss status = %d: %s", rec.Code, rec.Body.String())
	}
	got, err = st.GetItem(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TriageState != plugins.StateDismissed {
		t.Fatalf("dismissed state = %q", got.TriageState)
	}

	rec = performRequest(srv.Handler(), http.MethodPost, "/api/items/github:test-1/dispatch", map[string]any{
		"action": "triage_summary", "notes": "test",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("dispatch status = %d: %s", rec.Code, rec.Body.String())
	}
	got, err = st.GetItem(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TriageState != plugins.StateDispatched || got.DispatchSummary == "" {
		t.Fatalf("dispatch not persisted: state=%q summary=%q", got.TriageState, got.DispatchSummary)
	}
}

func TestPersonalTodoAPI(t *testing.T) {
	srv, _, _ := testServer(t)

	rec := performRequest(srv.Handler(), http.MethodGet, "/api/todos", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list todos status = %d: %s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Todos []store.PersonalTodo `json:"todos"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Todos) != 0 {
		t.Fatalf("initial todos = %+v, want empty", listed.Todos)
	}

	rec = performRequest(srv.Handler(), http.MethodPost, "/api/todos", map[string]string{
		"title": "Review release notes", "priority": "high",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create todo status = %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Todo store.PersonalTodo `json:"todo"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Todo.ID == "" || created.Todo.Title != "Review release notes" || created.Todo.Priority != plugins.PriorityHigh || created.Todo.Completed {
		t.Fatalf("created todo = %+v", created.Todo)
	}

	rec = performRequest(srv.Handler(), http.MethodPost, "/api/todos", map[string]string{"title": "  "})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty title status = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	todoPath := "/api/todos/" + created.Todo.ID
	rec = performRequest(srv.Handler(), http.MethodPatch, todoPath, map[string]bool{"completed": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("complete todo status = %d: %s", rec.Code, rec.Body.String())
	}
	var updated struct {
		Todo store.PersonalTodo `json:"todo"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if !updated.Todo.Completed {
		t.Fatalf("todo completed = false, want true")
	}

	rec = performRequest(srv.Handler(), http.MethodGet, "/api/todos", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Todos) != 1 || !listed.Todos[0].Completed {
		t.Fatalf("persisted todos = %+v", listed.Todos)
	}

	rec = performRequest(srv.Handler(), http.MethodDelete, todoPath, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete todo status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = performRequest(srv.Handler(), http.MethodPatch, "/api/todos/missing", map[string]bool{"completed": true})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing todo PATCH status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	rec = performRequest(srv.Handler(), http.MethodDelete, "/api/todos/missing", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing todo DELETE status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

func TestGitHubAuthNeverEchoesSecret(t *testing.T) {
	srv, _, env := testServer(t)
	secret := "github_pat_DO_NOT_ECHO"
	rec := performRequest(srv.Handler(), http.MethodPost, "/api/plugins/github/auth", map[string]any{
		"values": map[string]string{"GITHUB_TOKEN": secret, "GITHUB_USERNAME": "octocat"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("auth status = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("response echoed secret: %s", rec.Body.String())
	}
	raw, err := os.ReadFile(env.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "GITHUB_TOKEN="+secret) {
		t.Fatalf(".env did not contain saved token: %s", raw)
	}
}

func TestTogglePluginEnabled(t *testing.T) {
	configPath := t.TempDir() + string(os.PathSeparator) + "config.yaml"
	initialConfig := `plugins:
  confluence:
    enabled: true
    fast_schedule: "*/10 * * * *"
    full_schedule: "0 * * * *"
    settings:
      space_key: TEAM
`
	if err := os.WriteFile(configPath, []byte(initialConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.UI.ColumnOrder = []string{"unregistered"}
	registry := plugins.NewRegistry()
	registry.MustRegister(confluenceplugin.New())
	srv, err := NewServer(Dependencies{Config: cfg, Registry: registry})
	if err != nil {
		t.Fatal(err)
	}

	rec := performRequest(srv.Handler(), http.MethodPost, "/api/plugins/confluence/enabled", map[string]bool{"enabled": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("disable status = %d: %s", rec.Code, rec.Body.String())
	}
	var response struct {
		Plugin pluginMetadata `json:"plugin"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Plugin.ID != "confluence" || response.Plugin.Enabled {
		t.Fatalf("disable response plugin = %+v", response.Plugin)
	}
	persisted, err := config.Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	pc := persisted.PluginConfigFor("confluence")
	if pc.Enabled || pc.FastSchedule != "*/10 * * * *" || pc.Settings["space_key"] != "TEAM" {
		t.Fatalf("persisted config lost plugin settings: %+v", pc)
	}
	rec = performRequest(srv.Handler(), http.MethodGet, "/api/bootstrap", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("bootstrap status = %d: %s", rec.Code, rec.Body.String())
	}
	var disabledBootstrap struct {
		ServiceColumns []string         `json:"service_columns"`
		Plugins        []pluginMetadata `json:"plugins"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &disabledBootstrap); err != nil {
		t.Fatal(err)
	}
	if len(disabledBootstrap.ServiceColumns) != 0 {
		t.Fatalf("disabled service_columns = %v, want empty", disabledBootstrap.ServiceColumns)
	}
	if len(disabledBootstrap.Plugins) != 1 || disabledBootstrap.Plugins[0].ID != "confluence" || disabledBootstrap.Plugins[0].Enabled {
		t.Fatalf("disabled bootstrap plugins = %+v", disabledBootstrap.Plugins)
	}

	rec = performRequest(srv.Handler(), http.MethodPost, "/api/plugins/confluence/enabled", map[string]bool{"enabled": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("enable status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = performRequest(srv.Handler(), http.MethodGet, "/api/bootstrap", nil)
	var enabledBootstrap struct {
		ServiceColumns []string         `json:"service_columns"`
		Plugins        []pluginMetadata `json:"plugins"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &enabledBootstrap); err != nil {
		t.Fatal(err)
	}
	if len(enabledBootstrap.ServiceColumns) != 1 || enabledBootstrap.ServiceColumns[0] != "confluence" {
		t.Fatalf("enabled service_columns = %v, want [confluence]", enabledBootstrap.ServiceColumns)
	}
	if len(enabledBootstrap.Plugins) != 1 || !enabledBootstrap.Plugins[0].Enabled {
		t.Fatalf("enabled bootstrap plugins = %+v", enabledBootstrap.Plugins)
	}
}
