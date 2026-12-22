package dispatch

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/joshknutson/TriageDeck/internal/plugins"
)

// Request represents a Phase 2 dispatch invocation targeting a queue item.
type Request struct {
	Item     plugins.Item `json:"item"`
	Action   string       `json:"action"` // e.g. "triage_summary", "pr_review", "default"
	Notes    string       `json:"notes,omitempty"`
	IssuedBy string       `json:"issued_by,omitempty"`
}

// Result captures the outcome of dispatching an item to an automation/agent workflow.
type Result struct {
	DispatchID  string    `json:"dispatch_id"`
	Status      string    `json:"status"` // "stubbed", "queued", "completed", "failed"
	Summary     string    `json:"summary"`
	DispatchedAt time.Time `json:"dispatched_at"`
}

// Dispatcher is the Phase 2 extension hook for triggering external or local AI agent workflows
// (e.g., automated PR review, Salesforce case triage classification, runbook lookup).
type Dispatcher interface {
	Name() string
	Enabled() bool
	Dispatch(ctx context.Context, req Request) (Result, error)
}

// StubDispatcher is the Phase 1 placeholder implementation that logs a structured event
// and returns a deterministic stub result without calling any external agent.
type StubDispatcher struct {
	Logger *slog.Logger
}

// NewStubDispatcher creates a Phase 1 stub dispatcher.
func NewStubDispatcher(logger *slog.Logger) *StubDispatcher {
	if logger == nil {
		logger = slog.Default()
	}
	return &StubDispatcher{Logger: logger}
}

func (s *StubDispatcher) Name() string  { return "stub" }
func (s *StubDispatcher) Enabled() bool { return false }

func (s *StubDispatcher) Dispatch(_ context.Context, req Request) (Result, error) {
	now := time.Now().UTC()
	action := req.Action
	if action == "" {
		action = "triage_summary"
	}
	dispatchID := fmt.Sprintf("stub-%d", now.UnixNano())
	summary := fmt.Sprintf("[Phase 2 Stub] Dispatch hook logged for %s (%s) action=%s — connect a local agent skill to execute.", req.Item.PluginID, req.Item.ExternalID, action)

	s.Logger.Info("dispatch stub invoked",
		"dispatch_id", dispatchID,
		"item_id", req.Item.ID,
		"plugin_id", req.Item.PluginID,
		"action", action,
		"title", req.Item.Title,
	)

	return Result{
		DispatchID:   dispatchID,
		Status:       "stubbed",
		Summary:      summary,
		DispatchedAt: now,
	}, nil
}
