package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/joshknutson/TriageDeck/internal/brief"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/joshknutson/TriageDeck/internal/clidetect"
	"github.com/joshknutson/TriageDeck/internal/config"
	"github.com/joshknutson/TriageDeck/internal/dispatch"
	"github.com/joshknutson/TriageDeck/internal/loghub"
	"github.com/joshknutson/TriageDeck/internal/plugins"
	adoplugin "github.com/joshknutson/TriageDeck/internal/plugins/ado"
	demoplugin "github.com/joshknutson/TriageDeck/internal/plugins/demo"
	githubplugin "github.com/joshknutson/TriageDeck/internal/plugins/github"
	microsoft365plugin "github.com/joshknutson/TriageDeck/internal/plugins/microsoft365"
	salesforceplugin "github.com/joshknutson/TriageDeck/internal/plugins/salesforce"
	"github.com/joshknutson/TriageDeck/internal/scheduler"
	"github.com/joshknutson/TriageDeck/internal/store"
	"github.com/joshknutson/TriageDeck/internal/updater"
)

type Dependencies struct {
	Config         *config.Config
	Env            *config.EnvStore
	Store          *store.Store
	Registry       *plugins.Registry
	Scheduler      *scheduler.Scheduler
	Dispatcher     dispatch.Dispatcher
	Logger         *slog.Logger
	Updater        *updater.Checker
	Brief          *brief.Service
	OnApplyUpdate  func(context.Context) (updater.ApplyResult, error)
	Logs           *loghub.Hub
	DetectCLIsFunc func() clidetect.DetectedCLIs
}

type Server struct {
	deps   Dependencies
	router http.Handler
}

type pluginMetadata struct {
	ID            string            `json:"id"`
	DisplayName   string            `json:"display_name"`
	Description   string            `json:"description"`
	Icon          string            `json:"icon"`
	AccentColor   string            `json:"accent_color"`
	Configured    bool              `json:"configured"`
	AuthMode      string            `json:"auth_mode,omitempty"`
	SSOConfigured bool              `json:"sso_configured,omitempty"`
	IsStub        bool              `json:"is_stub,omitempty"`
	Enabled       bool              `json:"enabled"`
	AuthSpec      plugins.AuthSpec  `json:"auth_spec"`
	FieldSet      map[string]bool   `json:"field_set,omitempty"`
	FieldValues   map[string]string `json:"field_values,omitempty"`
	EnvStatus     map[string]bool   `json:"env_status"`
	SyncState     *syncStateJSON    `json:"sync_state,omitempty"`
	ScheduleInfo  *scheduleInfoJSON `json:"schedule_info,omitempty"`
}

type scheduleInfoJSON struct {
	FastSchedule string     `json:"fast_schedule"`
	FullSchedule string     `json:"full_schedule"`
	NextFastRun  *time.Time `json:"next_fast_run,omitempty"`
	NextFullRun  *time.Time `json:"next_full_run,omitempty"`
}

type syncStateJSON struct {
	PluginID     string     `json:"plugin_id"`
	LastFastSync *time.Time `json:"last_fast_sync,omitempty"`
	LastFullSync *time.Time `json:"last_full_sync,omitempty"`
	LastError    string     `json:"last_error,omitempty"`
	LastMessage  string     `json:"last_message,omitempty"`
	ItemCount    int        `json:"item_count"`
	UpdatedAt    time.Time  `json:"updated_at,omitempty"`
}

type bootstrapResponseJSON struct {
	Title          string                 `json:"title"`
	DefaultView    string                 `json:"default_view"`
	DefaultSort    string                 `json:"default_sort"`
	ColumnOrder    []string               `json:"column_order"`
	DemoMode       bool                   `json:"demo_mode"`
	Update         updater.Status         `json:"update"`
	ServiceColumns []string               `json:"service_columns"`
	Plugins        []pluginMetadata       `json:"plugins"`
	DetectedCLIs   clidetect.DetectedCLIs `json:"detected_clis"`
	AIBrief        *brief.StatusView      `json:"ai_brief,omitempty"`
	UI             map[string]any         `json:"ui"`
	Dispatcher     map[string]any         `json:"dispatcher"`
}

type syncResponse struct {
	Result    plugins.SyncResult `json:"result"`
	SyncState *syncStateJSON     `json:"sync_state,omitempty"`
}

func NewServer(deps Dependencies) (*Server, error) {
	if deps.Config == nil {
		deps.Config = config.Default()
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.Dispatcher == nil {
		deps.Dispatcher = dispatch.NewStubDispatcher(deps.Logger)
	}
	s := &Server{deps: deps}
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)

	staticFS, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, fmt.Errorf("load embedded static assets: %w", err)
	}
	r.Handle("/static/*", http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))))
	r.Get("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/static/triagedeck-icon.png", http.StatusMovedPermanently)
	})

	r.Get("/", s.serveTemplate("index.html"))
	r.Get("/setup", s.serveTemplate("setup.html"))
	r.Get("/plugins/{id}/logs", s.pluginLogsPage)

	r.Get("/api/health", s.health)
	r.Get("/api/bootstrap", s.bootstrap)
	r.Post("/api/update/check", s.checkUpdate)
	r.Get("/api/updates", s.getUpdates)
	r.Post("/api/updates/apply", s.applyUpdate)
	r.Get("/api/items", s.listItems)
	r.Post("/api/items/{id}/triage", s.triageItem)
	r.Post("/api/items/{id}/dispatch", s.dispatchItem)
	r.Get("/api/todos", s.listTodos)
	r.Post("/api/todos", s.createTodo)
	r.Patch("/api/todos/{id}", s.toggleTodo)
	r.Delete("/api/todos/{id}", s.deleteTodo)
	r.Get("/api/plugins", s.listPlugins)
	r.Get("/api/plugins/{id}/logs", s.pluginLogs)
	r.Delete("/api/plugins/{id}/logs", s.clearPluginLogs)
	r.Post("/api/plugins/{id}/enabled", s.setPluginEnabled)
	r.Post("/api/plugins/{id}/auth", s.pluginAuth)
	r.Get("/api/plugins/{id}/options", s.pluginFieldOptions)
	r.Post("/api/plugins/{id}/sync", s.pluginSync)
	r.Post("/api/plugins/microsoft365/signin", s.microsoft365SignIn)
	r.Get("/api/plugins/microsoft365/signin", s.microsoft365SignInStatus)
	r.Delete("/api/plugins/microsoft365/signin", s.cancelMicrosoft365SignIn)
	r.Post("/api/plugins/microsoft365/azcli", s.microsoft365AzureCLI)
	r.Get("/api/plugins/salesforce/sforgs", s.salesforceOrgs)
	r.Post("/api/plugins/salesforce/sfcli", s.salesforceCLI)
	r.Post("/api/plugins/ado/azcli", s.azureDevOpsCLI)
	r.Post("/api/plugins/github/ghcli", s.githubCLI)
	r.Post("/api/sync", s.syncAll)
	r.Post("/api/demo/seed", s.seedDemo)

	r.Get("/api/brief", s.briefStatus)
	r.Post("/api/brief/generate", s.briefGenerate)
	r.Post("/api/brief/settings", s.briefSettings)
	r.Post("/api/brief/ack", s.briefAck)

	s.router = r
	return s, nil
}

func (s *Server) Handler() http.Handler { return s.router }

func (s *Server) envLookup() plugins.EnvLookup {
	if s.deps.Env == nil {
		return func(key string) string { return os.Getenv(key) }
	}
	return s.deps.Env.Get
}

func (s *Server) serveTemplate(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tmpl, err := fs.ReadFile(assets, "templates/"+name)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(tmpl)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err any) {
	message := ""
	switch v := err.(type) {
	case error:
		message = v.Error()
	case string:
		message = v
	default:
		message = fmt.Sprint(v)
	}
	writeJSON(w, status, map[string]any{"error": message})
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "demo_mode": s.deps.Config.DemoMode})
}

func (s *Server) checkUpdate(w http.ResponseWriter, r *http.Request) {
	if s.deps.Updater == nil {
		writeJSON(w, http.StatusOK, updater.Status{CurrentVersion: "dev"})
		return
	}
	status, _ := s.deps.Updater.Check(r.Context(), true)
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) getUpdates(w http.ResponseWriter, r *http.Request) {
	if s.deps.Updater == nil {
		writeJSON(w, http.StatusOK, updater.Status{CurrentVersion: "dev"})
		return
	}
	if r.URL.Query().Get("force") == "1" {
		status, _ := s.deps.Updater.Check(r.Context(), true)
		writeJSON(w, http.StatusOK, status)
		return
	}
	writeJSON(w, http.StatusOK, s.deps.Updater.Status())
}

func (s *Server) applyUpdate(w http.ResponseWriter, r *http.Request) {
	if s.deps.OnApplyUpdate == nil {
		writeError(w, http.StatusConflict, updater.ErrSelfUpdateUnsupported)
		return
	}
	result, err := s.deps.OnApplyUpdate(r.Context())
	if err != nil {
		if errors.Is(err, updater.ErrNoUpdateAvailable) || errors.Is(err, updater.ErrSelfUpdateUnsupported) {
			writeError(w, http.StatusConflict, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) allSyncStates(ctx context.Context) map[string]store.SyncState {
	if s.deps.Store == nil {
		return map[string]store.SyncState{}
	}
	states, err := s.deps.Store.GetSyncStates(ctx)
	if err != nil {
		s.deps.Logger.Error("get sync states", "error", err)
		return map[string]store.SyncState{}
	}
	return states
}

func (s *Server) schedules() map[string]scheduler.ScheduleInfo {
	if s.deps.Scheduler == nil {
		return map[string]scheduler.ScheduleInfo{}
	}
	return s.deps.Scheduler.NextRuns()
}

func (s *Server) pluginMetadata(ctx context.Context) []pluginMetadata {
	states := s.allSyncStates(ctx)
	schedules := s.schedules()
	var pluginsToList []plugins.Plugin
	if s.deps.Registry != nil {
		order := s.deps.Config.UI.ColumnOrder
		if len(order) == 0 {
			order = config.DefaultColumnOrder
		}
		pluginsToList = s.deps.Registry.Ordered(order)
	}
	getenv := s.envLookup()
	out := make([]pluginMetadata, 0, len(pluginsToList))
	for _, p := range pluginsToList {
		if p.ID() == "demo" {
			continue
		}
		pc := s.deps.Config.PluginConfigFor(p.ID())
		auth := p.AuthSpec()
		envStatus := make(map[string]bool)
		fieldSet := make(map[string]bool)
		fieldValues := make(map[string]string)
		if auth.EnvKey != "" {
			set := strings.TrimSpace(getenv(auth.EnvKey)) != ""
			envStatus[auth.EnvKey] = set
			fieldSet[auth.EnvKey] = set
		}
		for _, field := range auth.AdditionalFields {
			val := strings.TrimSpace(getenv(field.EnvKey))
			set := val != ""
			envStatus[field.EnvKey] = set
			fieldSet[field.EnvKey] = set
			// Expose non-secret values (URLs, emails, usernames) so users can see & edit them.
			if !field.Secret && set {
				fieldValues[field.EnvKey] = val
			}
			for _, key := range []string{
				"SALESFORCE_AUTH_MODE", "SALESFORCE_SF_ORG",
				"ADO_AUTH_MODE", "GITHUB_AUTH_MODE", "M365_AUTH_MODE",
			} {
				if value := strings.TrimSpace(getenv(key)); value != "" {
					fieldValues[key] = value
				}
			}
		}
		meta := pluginMetadata{
			ID: p.ID(), DisplayName: p.DisplayName(), Description: p.Description(),
			Icon: p.Icon(), AccentColor: p.AccentColor(), Configured: p.IsConfigured(getenv),
			IsStub: isPhase1Stub(p.ID()), Enabled: pc.Enabled, AuthSpec: auth,
			FieldSet: fieldSet, FieldValues: fieldValues, EnvStatus: envStatus,
		}
		if p.ID() == "microsoft365" {
			meta.AuthMode = strings.TrimSpace(getenv("M365_AUTH_MODE"))
			meta.SSOConfigured = strings.TrimSpace(getenv("M365_REFRESH_TOKEN")) != ""
		}
		if state, ok := states[p.ID()]; ok {
			meta.SyncState = &syncStateJSON{
				PluginID: state.PluginID, LastFastSync: state.LastFastSync,
				LastFullSync: state.LastFullSync, LastError: state.LastError,
				LastMessage: state.LastMessage, ItemCount: state.ItemCount, UpdatedAt: state.UpdatedAt,
			}
		}
		if schedule, ok := schedules[p.ID()]; ok {
			meta.ScheduleInfo = &scheduleInfoJSON{
				FastSchedule: schedule.FastSchedule, FullSchedule: schedule.FullSchedule,
				NextFastRun: schedule.NextFastRun, NextFullRun: schedule.NextFullRun,
			}
		} else if pc.FastSchedule != "" || pc.FullSchedule != "" {
			meta.ScheduleInfo = &scheduleInfoJSON{FastSchedule: pc.FastSchedule, FullSchedule: pc.FullSchedule}
		}
		out = append(out, meta)
	}
	return out
}

func isPhase1Stub(pluginID string) bool {
	switch pluginID {
	case "datadog", "confluence", "jira":
		return true
	default:
		return false
	}
}

func (s *Server) bootstrap(w http.ResponseWriter, r *http.Request) {
	pluginMeta := s.pluginMetadata(r.Context())
	updateStatus := updater.Status{CurrentVersion: "dev"}
	if s.deps.Updater != nil {
		updateStatus = s.deps.Updater.Status()
	}
	columnOrder := append([]string(nil), s.deps.Config.UI.ColumnOrder...)
	if len(columnOrder) == 0 {
		columnOrder = append([]string(nil), config.DefaultColumnOrder...)
	}
	filteredColumns := make([]string, 0, len(columnOrder))
	enabledPlugins := make(map[string]bool, len(pluginMeta))
	for _, plugin := range pluginMeta {
		if plugin.Enabled {
			enabledPlugins[plugin.ID] = true
		}
	}
	seenColumns := make(map[string]bool, len(enabledPlugins))
	for _, id := range columnOrder {
		if id != "" && enabledPlugins[id] && !seenColumns[id] {
			filteredColumns = append(filteredColumns, id)
			seenColumns[id] = true
		}
	}
	for _, plugin := range pluginMeta {
		if plugin.Enabled && !seenColumns[plugin.ID] {
			filteredColumns = append(filteredColumns, plugin.ID)
			seenColumns[plugin.ID] = true
		}
	}
	detectCLIs := s.deps.DetectCLIsFunc
	if detectCLIs == nil {
		detectCLIs = clidetect.Detect
	}
	var aiBrief *brief.StatusView
	if s.deps.Brief != nil {
		if view, err := s.deps.Brief.Status(r.Context()); err == nil {
			aiBrief = &view
		}
	}
	writeJSON(w, http.StatusOK, bootstrapResponseJSON{
		Title:          s.deps.Config.UI.Title,
		DefaultView:    s.deps.Config.UI.DefaultView,
		DefaultSort:    s.deps.Config.UI.DefaultSort,
		ColumnOrder:    filteredColumns,
		DemoMode:       s.deps.Config.DemoMode,
		Update:         updateStatus,
		ServiceColumns: filteredColumns,
		Plugins:        pluginMeta,
		DetectedCLIs:   detectCLIs(),
		AIBrief:        aiBrief,
		UI: map[string]any{
			"title":        s.deps.Config.UI.Title,
			"default_view": s.deps.Config.UI.DefaultView,
			"default_sort": s.deps.Config.UI.DefaultSort,
			"column_order": filteredColumns,
		},
		Dispatcher: map[string]any{
			"name":    s.deps.Dispatcher.Name(),
			"enabled": s.deps.Dispatcher.Enabled(),
		},
	})
}

func (s *Server) listItems(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "item store is unavailable")
		return
	}
	filter := store.ItemFilter{
		PluginID: strings.TrimSpace(r.URL.Query().Get("plugin")),
		Query:    strings.TrimSpace(r.URL.Query().Get("q")),
		SortBy:   strings.TrimSpace(r.URL.Query().Get("sort")),
	}
	if filter.SortBy == "" {
		filter.SortBy = s.deps.Config.UI.DefaultSort
	}
	switch filter.SortBy {
	case "priority", "updated", "due":
	default:
		filter.SortBy = "priority"
	}
	if rawPriority := strings.TrimSpace(r.URL.Query().Get("priority")); rawPriority != "" {
		filter.Priority = plugins.NormalizePriority(rawPriority)
	}
	rawState := strings.TrimSpace(r.URL.Query().Get("state"))
	if rawState == "" {
		rawState = "active,dispatched"
	}
	if rawState != "all" {
		for _, part := range strings.Split(rawState, ",") {
			state := plugins.TriageState(strings.TrimSpace(part))
			if plugins.ValidTriageState(state) {
				filter.States = append(filter.States, state)
			}
		}
	}
	items, err := s.deps.Store.ListItems(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	all, err := s.deps.Store.ListItems(r.Context(), store.ItemFilter{SortBy: "priority"})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	counts := map[string]int{"active": 0, "snoozed": 0, "dismissed": 0, "dispatched": 0, "critical": 0}
	for _, item := range all {
		if !s.deps.Config.PluginConfigFor(item.PluginID).Enabled {
			continue
		}
		switch item.TriageState {
		case plugins.StateActive:
			counts["active"]++
			if item.Priority == plugins.PriorityCritical {
				counts["critical"]++
			}
		case plugins.StateSnoozed:
			counts["snoozed"]++
		case plugins.StateDismissed:
			counts["dismissed"]++
		case plugins.StateDispatched:
			counts["dispatched"]++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "counts": counts})
}

type triageRequest struct {
	State         plugins.TriageState `json:"state"`
	SnoozeMinutes int                 `json:"snooze_minutes"`
	SnoozeUntil   string              `json:"snooze_until"`
}

func (s *Server) triageItem(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "item store is unavailable")
		return
	}
	id, err := url.PathUnescape(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid item id")
		return
	}
	var body triageRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.State != plugins.StateActive && body.State != plugins.StateSnoozed && body.State != plugins.StateDismissed {
		writeError(w, http.StatusBadRequest, "state must be active, snoozed, or dismissed")
		return
	}
	var until *time.Time
	if body.State == plugins.StateSnoozed {
		if strings.TrimSpace(body.SnoozeUntil) != "" {
			parsed, err := time.Parse(time.RFC3339, body.SnoozeUntil)
			if err != nil {
				writeError(w, http.StatusBadRequest, "snooze_until must be RFC3339")
				return
			}
			until = &parsed
		} else {
			minutes := body.SnoozeMinutes
			if minutes == 0 {
				minutes = 60
			}
			if minutes < 1 {
				writeError(w, http.StatusBadRequest, "snooze_minutes must be positive")
				return
			}
			t := time.Now().UTC().Add(time.Duration(minutes) * time.Minute)
			until = &t
		}
	}
	if err := s.deps.Store.UpdateTriageState(r.Context(), id, body.State, until); err != nil {
		if strings.Contains(err.Error(), "not found") {
			writeError(w, http.StatusNotFound, err)
		} else {
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	item, err := s.deps.Store.GetItem(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

type dispatchRequest struct {
	Action string `json:"action"`
	Notes  string `json:"notes"`
}

func (s *Server) dispatchItem(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "item store is unavailable")
		return
	}
	id, err := url.PathUnescape(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid item id")
		return
	}
	item, err := s.deps.Store.GetItem(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	var body dispatchRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(body.Action) == "" {
		body.Action = "triage_summary"
	}
	result, err := s.deps.Dispatcher.Dispatch(r.Context(), dispatch.Request{Item: item, Action: body.Action, Notes: body.Notes})
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if err := s.deps.Store.RecordDispatch(r.Context(), item.ID, item.PluginID, result.DispatchID, body.Action, result.Status, result.Summary, result.DispatchedAt); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	item, err = s.deps.Store.GetItem(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": result, "item": item})
}

func (s *Server) listTodos(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "todo store is unavailable")
		return
	}
	todos, err := s.deps.Store.ListTodos(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if todos == nil {
		todos = []store.PersonalTodo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"todos": todos})
}

func (s *Server) createTodo(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "todo store is unavailable")
		return
	}
	var body struct {
		Title    string           `json:"title"`
		Priority plugins.Priority `json:"priority"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	body.Title = strings.TrimSpace(body.Title)
	if body.Title == "" {
		writeError(w, http.StatusBadRequest, "title is required")
		return
	}
	todo, err := s.deps.Store.CreateTodo(r.Context(), body.Title, plugins.NormalizePriority(string(body.Priority)))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"todo": todo})
}

func (s *Server) toggleTodo(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "todo store is unavailable")
		return
	}
	var body struct {
		Completed *bool `json:"completed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Completed == nil {
		writeError(w, http.StatusBadRequest, "completed is required")
		return
	}
	todo, err := s.deps.Store.ToggleTodo(r.Context(), chi.URLParam(r, "id"), *body.Completed)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			writeError(w, http.StatusNotFound, err)
		} else {
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"todo": todo})
}

func (s *Server) deleteTodo(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "todo store is unavailable")
		return
	}
	if err := s.deps.Store.DeleteTodo(r.Context(), chi.URLParam(r, "id")); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			writeError(w, http.StatusNotFound, err)
		} else {
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listPlugins(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.pluginMetadata(r.Context()))
}

func (s *Server) pluginLogsPage(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	displayName, ok := s.pluginDisplayName(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	tmpl, err := template.ParseFS(assets, "templates/logs.html")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl.Execute(w, struct {
		ID          string
		DisplayName string
	}{ID: id, DisplayName: displayName}); err != nil {
		s.deps.Logger.Error("render plugin logs page", "plugin_id", id, "error", err)
	}
}

func (s *Server) pluginDisplayName(id string) (string, bool) {
	if id == "all" {
		return "All Plugins", true
	}
	if s.deps.Registry == nil {
		return "", false
	}
	plugin, ok := s.deps.Registry.Get(id)
	if !ok {
		return "", false
	}
	return plugin.DisplayName(), true
}

func (s *Server) pluginLogs(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, ok := s.pluginDisplayName(id); !ok {
		http.NotFound(w, r)
		return
	}
	if s.deps.Logs == nil {
		writeError(w, http.StatusServiceUnavailable, "log history is unavailable")
		return
	}
	if streamRequested(r) {
		s.streamPluginLogs(w, r, id)
		return
	}
	entries := s.deps.Logs.Entries(id)
	if entries == nil {
		entries = []loghub.Entry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugin_id": id, "entries": entries})
}

func streamRequested(r *http.Request) bool {
	value := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("stream")))
	return value == "1" || value == "true" || strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream")
}

func (s *Server) streamPluginLogs(w http.ResponseWriter, r *http.Request, id string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming is unavailable")
		return
	}
	history, entries, unsubscribe := s.deps.Logs.Subscribe(id)
	defer unsubscribe()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
		s.deps.Logger.Error("start plugin log stream", "plugin_id", id, "error", err)
		return
	}
	flusher.Flush()
	for _, entry := range history {
		if r.Context().Err() != nil {
			return
		}
		if err := writeLogEvent(w, entry); err != nil {
			s.deps.Logger.Error("write plugin log stream", "plugin_id", id, "error", err)
			return
		}
		flusher.Flush()
	}

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case entry, ok := <-entries:
			if !ok {
				return
			}
			if err := writeLogEvent(w, entry); err != nil {
				s.deps.Logger.Error("write plugin log stream", "plugin_id", id, "error", err)
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func writeLogEvent(w http.ResponseWriter, entry loghub.Entry) error {
	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("encode log entry: %w", err)
	}
	_, err = fmt.Fprintf(w, "event: log\ndata: %s\n\n", data)
	return err
}

func (s *Server) clearPluginLogs(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, ok := s.pluginDisplayName(id); !ok {
		http.NotFound(w, r)
		return
	}
	if s.deps.Logs == nil {
		writeError(w, http.StatusServiceUnavailable, "log history is unavailable")
		return
	}
	s.deps.Logs.Clear(id)
	w.WriteHeader(http.StatusNoContent)
}

type authRequest struct {
	Values map[string]string `json:"values"`
}

type pluginEnabledRequest struct {
	Enabled *bool `json:"enabled"`
}

func (s *Server) setPluginEnabled(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "demo" {
		writeError(w, http.StatusBadRequest, "demo plugin cannot be enabled or disabled")
		return
	}
	if s.deps.Registry == nil {
		writeError(w, http.StatusNotFound, "plugin not found")
		return
	}
	if _, ok := s.deps.Registry.Get(id); !ok {
		writeError(w, http.StatusNotFound, "plugin not found")
		return
	}
	var body pluginEnabledRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled must be a boolean")
		return
	}
	if err := s.deps.Config.SetPluginEnabled(id, *body.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	for _, meta := range s.pluginMetadata(r.Context()) {
		if meta.ID == id {
			writeJSON(w, http.StatusOK, map[string]any{"plugin": meta})
			return
		}
	}
	writeError(w, http.StatusNotFound, "plugin not found")
}

func (s *Server) pluginAuth(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if s.deps.Registry == nil {
		writeError(w, http.StatusNotFound, "plugin not found")
		return
	}
	p, ok := s.deps.Registry.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "plugin not found")
		return
	}
	var body authRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	allowed := make(map[string]bool)
	auth := p.AuthSpec()
	if auth.EnvKey != "" {
		allowed[auth.EnvKey] = true
	}
	for _, field := range auth.AdditionalFields {
		if field.EnvKey != "" {
			allowed[field.EnvKey] = true
		}
	}
	if id == "microsoft365" {
		for _, key := range []string{"M365_REFRESH_TOKEN", "M365_TOKEN_EXPIRES_AT", "M365_AUTH_MODE"} {
			allowed[key] = true
		}
	}
	updates := make(map[string]string)
	for key, value := range body.Values {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if !allowed[key] {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("environment key %q is not allowed for plugin %q", key, id))
			return
		}
		updates[key] = value
	}
	if s.deps.Env == nil {
		writeError(w, http.StatusServiceUnavailable, ".env store is unavailable")
		return
	}
	if err := s.deps.Env.SetMany(updates); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	meta := s.pluginMetadata(r.Context())
	var found *pluginMetadata
	for i := range meta {
		if meta[i].ID == id {
			found = &meta[i]
			break
		}
	}
	if found == nil {
		writeError(w, http.StatusNotFound, "plugin not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"configured": found.Configured,
		"field_set":  found.FieldSet,
		"env_status": found.EnvStatus,
	})
}

type microsoft365SignInRequest struct {
	TenantID string `json:"tenant_id"`
	ClientID string `json:"client_id"`
}

func (s *Server) microsoft365Plugin() (*microsoft365plugin.Plugin, bool) {
	if s.deps.Registry == nil {
		return nil, false
	}
	registered, ok := s.deps.Registry.Get("microsoft365")
	if !ok {
		return nil, false
	}
	p, ok := registered.(*microsoft365plugin.Plugin)
	return p, ok
}

func (s *Server) microsoft365SignIn(w http.ResponseWriter, r *http.Request) {
	p, ok := s.microsoft365Plugin()
	if !ok {
		writeError(w, http.StatusNotFound, "Microsoft 365 plugin is unavailable")
		return
	}
	if s.deps.Env == nil {
		writeError(w, http.StatusServiceUnavailable, ".env store is unavailable")
		return
	}
	var body microsoft365SignInRequest
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	tenantID := strings.TrimSpace(body.TenantID)
	if tenantID == "" {
		tenantID = strings.TrimSpace(s.envLookup()("M365_TENANT_ID"))
	}
	clientID := strings.TrimSpace(body.ClientID)
	if clientID == "" {
		clientID = strings.TrimSpace(s.envLookup()("M365_CLIENT_ID"))
	}
	status, err := p.StartSignIn(r.Context(), tenantID, clientID, func(token microsoft365plugin.TokenResponse) error {
		expiresAt := token.ExpiresAt
		if expiresAt.IsZero() {
			expiresAt = time.Now().Add(time.Duration(token.ExpiresIn) * time.Second)
		}
		updates := map[string]string{
			"M365_ACCESS_TOKEN":     token.AccessToken,
			"M365_REFRESH_TOKEN":    token.RefreshToken,
			"M365_TOKEN_EXPIRES_AT": expiresAt.UTC().Format(time.RFC3339),
			"M365_AUTH_MODE":        "",
		}
		if tenantID != "" {
			updates["M365_TENANT_ID"] = tenantID
		}
		if clientID != "" {
			updates["M365_CLIENT_ID"] = clientID
		}
		if err := s.deps.Env.SetMany(updates); err != nil {
			return fmt.Errorf("save Microsoft sign-in credentials: %w", err)
		}
		s.triggerFastSync("microsoft365")
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) microsoft365SignInStatus(w http.ResponseWriter, _ *http.Request) {
	p, ok := s.microsoft365Plugin()
	if !ok {
		writeError(w, http.StatusNotFound, "Microsoft 365 plugin is unavailable")
		return
	}
	writeJSON(w, http.StatusOK, p.GetSignInStatus())
}

func (s *Server) cancelMicrosoft365SignIn(w http.ResponseWriter, _ *http.Request) {
	p, ok := s.microsoft365Plugin()
	if !ok {
		writeError(w, http.StatusNotFound, "Microsoft 365 plugin is unavailable")
		return
	}
	p.CancelSignIn()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) microsoft365AzureCLI(w http.ResponseWriter, r *http.Request) {
	p, ok := s.microsoft365Plugin()
	if !ok {
		writeError(w, http.StatusNotFound, "Microsoft 365 plugin is unavailable")
		return
	}
	if s.deps.Env == nil {
		writeError(w, http.StatusServiceUnavailable, ".env store is unavailable")
		return
	}
	if _, err := p.TestAzCLI(r.Context()); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.deps.Env.SetMany(map[string]string{"M365_AUTH_MODE": "az_cli"}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.triggerFastSync("microsoft365")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": "az_cli"})
}

type salesforceCLIRequest struct {
	TargetOrg string `json:"target_org"`
}

func (s *Server) salesforcePlugin() (*salesforceplugin.Plugin, bool) {
	if s.deps.Registry == nil {
		return nil, false
	}
	registered, ok := s.deps.Registry.Get("salesforce")
	if !ok {
		return nil, false
	}
	p, ok := registered.(*salesforceplugin.Plugin)
	return p, ok
}

func (s *Server) salesforceOrgs(w http.ResponseWriter, r *http.Request) {
	p, ok := s.salesforcePlugin()
	if !ok {
		writeError(w, http.StatusNotFound, "Salesforce plugin is unavailable")
		return
	}
	orgs, err := p.ListSFOrgs(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, orgs)
}

func (s *Server) salesforceCLI(w http.ResponseWriter, r *http.Request) {
	p, ok := s.salesforcePlugin()
	if !ok {
		writeError(w, http.StatusNotFound, "Salesforce plugin is unavailable")
		return
	}
	if s.deps.Env == nil {
		writeError(w, http.StatusServiceUnavailable, ".env store is unavailable")
		return
	}
	var body salesforceCLIRequest
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	targetOrg := strings.TrimSpace(body.TargetOrg)
	info, err := p.TestSFCLI(r.Context(), targetOrg)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	org := targetOrg
	if org == "" {
		org = strings.TrimSpace(info.Alias)
		if org == "" {
			org = strings.TrimSpace(info.Username)
		}
	}
	if strings.TrimSpace(info.InstanceURL) == "" || org == "" {
		writeError(w, http.StatusBadGateway, "Salesforce CLI returned incomplete org information")
		return
	}
	if err := s.deps.Env.SetMany(map[string]string{
		"SALESFORCE_AUTH_MODE":    "sf_cli",
		"SALESFORCE_INSTANCE_URL": info.InstanceURL,
		"SALESFORCE_SF_ORG":       org,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.triggerFastSync("salesforce")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "org": info})
}

type adoCLIRequest struct {
	OrgURL string `json:"org_url"`
}

func (s *Server) azureDevOpsPlugin() (*adoplugin.Plugin, bool) {
	if s.deps.Registry == nil {
		return nil, false
	}
	registered, ok := s.deps.Registry.Get("ado")
	if !ok {
		return nil, false
	}
	p, ok := registered.(*adoplugin.Plugin)
	return p, ok
}

func (s *Server) azureDevOpsCLI(w http.ResponseWriter, r *http.Request) {
	p, ok := s.azureDevOpsPlugin()
	if !ok {
		writeError(w, http.StatusNotFound, "Azure DevOps plugin is unavailable")
		return
	}
	if s.deps.Env == nil {
		writeError(w, http.StatusServiceUnavailable, ".env store is unavailable")
		return
	}
	var body adoCLIRequest
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	orgURL := strings.TrimSpace(body.OrgURL)
	if orgURL == "" {
		orgURL = strings.TrimSpace(s.envLookup()("ADO_ORG_URL"))
	}
	if orgURL == "" {
		writeError(w, http.StatusBadRequest, "ADO_ORG_URL is required; enter your Azure DevOps organization URL")
		return
	}
	if _, err := p.TestAzCLI(r.Context()); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	updates := map[string]string{"ADO_AUTH_MODE": "az_cli"}
	if strings.TrimSpace(body.OrgURL) != "" {
		updates["ADO_ORG_URL"] = orgURL
	}
	if err := s.deps.Env.SetMany(updates); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.triggerFastSync("ado")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": "az_cli"})
}

func (s *Server) githubPlugin() (*githubplugin.Plugin, bool) {
	if s.deps.Registry == nil {
		return nil, false
	}
	registered, ok := s.deps.Registry.Get("github")
	if !ok {
		return nil, false
	}
	p, ok := registered.(*githubplugin.Plugin)
	return p, ok
}

func (s *Server) githubCLI(w http.ResponseWriter, r *http.Request) {
	p, ok := s.githubPlugin()
	if !ok {
		writeError(w, http.StatusNotFound, "GitHub plugin is unavailable")
		return
	}
	if s.deps.Env == nil {
		writeError(w, http.StatusServiceUnavailable, ".env store is unavailable")
		return
	}
	if _, err := p.TestGHCLI(r.Context()); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.deps.Env.SetMany(map[string]string{"GITHUB_AUTH_MODE": "gh_cli"}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.triggerFastSync("github")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": "gh_cli"})
}

func (s *Server) triggerFastSync(pluginID string) {
	if s.deps.Scheduler == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, err := s.deps.Scheduler.TriggerPlugin(ctx, pluginID, plugins.SyncModeFull); err != nil {
			s.deps.Logger.Error("trigger asynchronous plugin full sync", "plugin_id", pluginID, "error", err)
		}
	}()
}

type syncRequest struct {
	Mode plugins.SyncMode `json:"mode"`
}

func (s *Server) pluginFieldOptions(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	p, ok := s.deps.Registry.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, fmt.Errorf("unknown plugin %q", id))
		return
	}
	field := strings.TrimSpace(r.URL.Query().Get("field"))
	if field == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("field query parameter is required"))
		return
	}
	provider, ok := p.(plugins.FieldOptionProvider)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"field": field, "options": []plugins.FieldOption{}})
		return
	}
	options, err := provider.ListFieldOptions(r.Context(), field, s.envLookup())
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if options == nil {
		options = []plugins.FieldOption{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"field": field, "options": options})
}

func (s *Server) pluginSync(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var body syncRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	mode := body.Mode
	if mode == "" {
		mode = plugins.SyncModeFast
	}
	if mode != plugins.SyncModeFast && mode != plugins.SyncModeFull {
		writeError(w, http.StatusBadRequest, "mode must be fast or full")
		return
	}
	if s.deps.Scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "scheduler is unavailable")
		return
	}
	result, err := s.deps.Scheduler.TriggerPlugin(r.Context(), id, mode)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	states := s.allSyncStates(r.Context())
	var state *syncStateJSON
	if found, ok := states[id]; ok {
		state = &syncStateJSON{
			PluginID: found.PluginID, LastFastSync: found.LastFastSync,
			LastFullSync: found.LastFullSync, LastError: found.LastError,
			LastMessage: found.LastMessage, ItemCount: found.ItemCount, UpdatedAt: found.UpdatedAt,
		}
	}
	writeJSON(w, http.StatusOK, syncResponse{Result: result, SyncState: state})
}

func (s *Server) syncAll(w http.ResponseWriter, r *http.Request) {
	if s.deps.Config.DemoMode {
		s.seedDemo(w, r)
		return
	}
	if s.deps.Scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "scheduler is unavailable")
		return
	}
	s.deps.Scheduler.TriggerAll(r.Context(), plugins.SyncModeFull)
	writeJSON(w, http.StatusOK, map[string]any{"status": "synced", "demo_mode": false})
}

func (s *Server) seedDemo(w http.ResponseWriter, r *http.Request) {
	if !s.deps.Config.DemoMode {
		writeError(w, http.StatusBadRequest, "demo seeding is disabled outside demo mode")
		return
	}
	if s.deps.Store != nil {
		items := demoplugin.SeedItems(time.Now().UTC())
		if _, err := s.deps.Store.UpsertItems(r.Context(), "demo", items, false); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	if s.deps.Scheduler != nil {
		if _, err := s.deps.Scheduler.TriggerPlugin(r.Context(), "demo", plugins.SyncModeFast); err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "seeded", "demo_mode": s.deps.Config.DemoMode})
}
