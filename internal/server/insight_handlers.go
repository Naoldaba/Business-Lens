package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/store"
)

// Phase 9: automated insights handlers (docs/implementation_plan.md Phase 9; spec
// §3.E, §10). These expose the detected signals, their triage, the on-demand scan,
// and governed metric targets. Every insight the UI shows is a hypothesis — the
// payload and is_hypothesis flag make that explicit.

func (s *Server) handleListInsights(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && status != "open" && status != "dismissed" && status != "confirmed" {
		writeError(w, http.StatusBadRequest, "invalid_request", "status must be open, dismissed, or confirmed")
		return
	}
	insights, err := s.store.ListInsights(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		status, parseLimit(r, 200))
	if err != nil {
		s.internalError(w, r, "list insights", err)
		return
	}
	if insights == nil {
		insights = []store.Insight{}
	}
	open, _ := s.store.OpenInsightCount(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	writeJSON(w, http.StatusOK, map[string]any{"insights": insights, "open": open})
}

type insightStatusRequest struct {
	Status string `json:"status"`
}

func (s *Server) handleSetInsightStatus(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req insightStatusRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Status != "open" && req.Status != "dismissed" && req.Status != "confirmed" {
		writeError(w, http.StatusBadRequest, "invalid_request", "status must be open, dismissed, or confirmed")
		return
	}
	err := s.store.SetInsightStatus(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), req.Status, logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no insight with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "set insight status", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": req.Status})
}

// handleScanInsights runs detection now for the caller's org (a "scan now"
// action). Generation is idempotent, so repeated scans never duplicate a signal.
func (s *Server) handleScanInsights(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	outcome, err := s.generateInsights(r.Context(),
		caller.Session.OrganizationID, caller.User.ID, logging.CorrelationID(r.Context()))
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "error", "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "scanned",
		"series_analyzed": outcome.SeriesAnalyzed,
		"detected":        outcome.Detected,
		"new":             outcome.New,
		"alerts_fired":    outcome.AlertsFired,
	})
}

// --- Governed metric targets ---------------------------------------------

func (s *Server) handleListTargets(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	targets, err := s.store.ListTargets(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list targets", err)
		return
	}
	if targets == nil {
		targets = []store.MetricTarget{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"targets": targets})
}

type targetRequest struct {
	TargetValue float64 `json:"target_value"`
	Comparison  string  `json:"comparison"`
	Note        string  `json:"note"`
}

func (s *Server) handleSetTarget(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID
	metricID := r.PathValue("id")

	var req targetRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Comparison != "" && req.Comparison != "gte" && req.Comparison != "lte" {
		writeError(w, http.StatusBadRequest, "invalid_request", "comparison must be gte or lte")
		return
	}
	// The metric must exist for this tenant (never target a phantom metric).
	if _, err := s.store.MetricByID(r.Context(), orgID, userID, metricID); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "invalid_request", "no metric with that id")
		return
	} else if err != nil {
		s.internalError(w, r, "load metric", err)
		return
	}

	t, err := s.store.UpsertTarget(r.Context(), store.UpsertTargetInput{
		OrgID: orgID, ActorUserID: userID, MetricID: metricID,
		TargetValue: req.TargetValue, Comparison: req.Comparison,
		Note: strings.TrimSpace(req.Note), CorrelationID: logging.CorrelationID(r.Context()),
	})
	if err != nil {
		s.internalError(w, r, "set target", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"target": t})
}

func (s *Server) handleDeleteTarget(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	err := s.store.DeleteTarget(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no target for that metric")
		return
	}
	if err != nil {
		s.internalError(w, r, "delete target", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}
