package web

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/joshknutson/TriageDeck/internal/brief"
)

func (s *Server) briefStatus(w http.ResponseWriter, r *http.Request) {
	if s.deps.Brief == nil {
		writeError(w, http.StatusServiceUnavailable, "ai brief service is unavailable")
		return
	}
	status, err := s.deps.Brief.Status(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	stored, err := s.deps.Brief.GetBrief(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ai_brief": status,
		"brief":    stored,
	})
}

func (s *Server) briefGenerate(w http.ResponseWriter, r *http.Request) {
	if s.deps.Brief == nil {
		writeError(w, http.StatusServiceUnavailable, "ai brief service is unavailable")
		return
	}
	var req struct {
		Force *bool `json:"force"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	force := true
	if req.Force != nil {
		force = *req.Force
	}
	generated, err := s.deps.Brief.Generate(r.Context(), force)
	if err != nil {
		statusCode := http.StatusBadGateway
		switch {
		case errors.Is(err, brief.ErrDisabled), errors.Is(err, brief.ErrAlreadyRunning), errors.Is(err, brief.ErrNoCLIProvider):
			statusCode = http.StatusConflict
		}
		writeError(w, statusCode, err)
		return
	}
	status, _ := s.deps.Brief.Status(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"ai_brief": status,
		"brief":    generated,
	})
}

func (s *Server) briefSettings(w http.ResponseWriter, r *http.Request) {
	if s.deps.Brief == nil {
		writeError(w, http.StatusServiceUnavailable, "ai brief service is unavailable")
		return
	}
	var cfg brief.Config
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := s.deps.Brief.SaveConfig(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	status, err := s.deps.Brief.Status(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ai_brief": status})
}

func (s *Server) briefAck(w http.ResponseWriter, r *http.Request) {
	if s.deps.Brief == nil {
		writeError(w, http.StatusServiceUnavailable, "ai brief service is unavailable")
		return
	}
	if err := s.deps.Brief.AckAlert(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
