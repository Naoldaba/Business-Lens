package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/semantic"
	"github.com/business-lens/business-lens/internal/store"
)

// Phase 8: scheduled KPI alerts (docs/implementation_plan.md Phase 8; spec §3.E
// subset, §7.8). Alerts subscribe a governed metric to a threshold; the scheduler
// evaluates them and records one event per occurrence. These handlers manage the
// subscriptions and the alerts inbox.

var validComparisons = map[string]bool{
	"gt": true, "gte": true, "lt": true, "lte": true, "eq": true, "neq": true,
}
var validCadences = map[string]bool{"hourly": true, "daily": true, "weekly": true}

// comparisonLabel renders an operator for prose ("gt" → "above").
func comparisonLabel(op string) string {
	switch op {
	case "gt":
		return "above"
	case "gte":
		return "at or above"
	case "lt":
		return "below"
	case "lte":
		return "at or below"
	case "eq":
		return "equal to"
	case "neq":
		return "not equal to"
	}
	return op
}

// breaches reports whether value satisfies the breach condition value <op> threshold.
func breaches(value, threshold float64, op string) bool {
	switch op {
	case "gt":
		return value > threshold
	case "gte":
		return value >= threshold
	case "lt":
		return value < threshold
	case "lte":
		return value <= threshold
	case "eq":
		return value == threshold
	case "neq":
		return value != threshold
	}
	return false
}

// --- CRUD ----------------------------------------------------------------

func (s *Server) handleListAlerts(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	alerts, err := s.store.ListAlerts(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list alerts", err)
		return
	}
	if alerts == nil {
		alerts = []store.Alert{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": alerts})
}

var validSeverities = map[string]bool{"info": true, "warning": true, "critical": true}

type alertRequest struct {
	MetricID    string   `json:"metric_id"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`         // threshold (default) | anomaly
	MinSeverity string   `json:"min_severity"` // anomaly kind: info|warning|critical
	Comparison  string   `json:"comparison"`
	Threshold   float64  `json:"threshold"`
	Cadence     string   `json:"cadence"`
	Recipients  []string `json:"recipients"`
}

func (s *Server) handleCreateAlert(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req alertRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.MetricID = strings.TrimSpace(req.MetricID)
	req.Name = strings.TrimSpace(req.Name)
	if req.MetricID == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "metric_id is required")
		return
	}
	if req.Kind != "anomaly" {
		req.Kind = "threshold"
	}
	if req.Kind == "anomaly" {
		// An anomaly alert fires from the insight engine on a detected signal, so a
		// threshold/comparison is not meaningful — default them for the NOT NULL
		// columns and validate the severity gate instead.
		if req.MinSeverity == "" {
			req.MinSeverity = "warning"
		}
		if !validSeverities[req.MinSeverity] {
			writeError(w, http.StatusBadRequest, "invalid_request", "min_severity must be info, warning, or critical")
			return
		}
		req.Comparison = "gt"
	} else if !validComparisons[req.Comparison] {
		writeError(w, http.StatusBadRequest, "invalid_request", "comparison must be one of gt, gte, lt, lte, eq, neq")
		return
	}
	if req.Cadence == "" {
		req.Cadence = "daily"
	}
	if !validCadences[req.Cadence] {
		writeError(w, http.StatusBadRequest, "invalid_request", "cadence must be hourly, daily, or weekly")
		return
	}
	// The metric must exist for this tenant (never subscribe to a phantom metric).
	metric, err := s.store.MetricByID(r.Context(), caller.Session.OrganizationID, caller.User.ID, req.MetricID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "invalid_request", "no metric with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "load metric", err)
		return
	}
	if req.Name == "" {
		if req.Kind == "anomaly" {
			req.Name = fmt.Sprintf("%s anomalies (%s+)", metric.DisplayName, req.MinSeverity)
		} else {
			req.Name = fmt.Sprintf("%s %s %g", metric.DisplayName, comparisonLabel(req.Comparison), req.Threshold)
		}
	}

	alert, err := s.store.CreateAlert(r.Context(), store.CreateAlertInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		MetricID:      req.MetricID,
		Name:          req.Name,
		Kind:          req.Kind,
		MinSeverity:   req.MinSeverity,
		Comparison:    req.Comparison,
		Threshold:     req.Threshold,
		Cadence:       req.Cadence,
		Recipients:    normalizeRecipients(req.Recipients),
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if err != nil {
		s.internalError(w, r, "create alert", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"alert": alert})
}

type updateAlertRequest struct {
	Name       *string   `json:"name"`
	Comparison *string   `json:"comparison"`
	Threshold  *float64  `json:"threshold"`
	Cadence    *string   `json:"cadence"`
	Recipients *[]string `json:"recipients"`
	Enabled    *bool     `json:"enabled"`
}

func (s *Server) handleUpdateAlert(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req updateAlertRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Comparison != nil && !validComparisons[*req.Comparison] {
		writeError(w, http.StatusBadRequest, "invalid_request", "comparison must be one of gt, gte, lt, lte, eq, neq")
		return
	}
	if req.Cadence != nil && !validCadences[*req.Cadence] {
		writeError(w, http.StatusBadRequest, "invalid_request", "cadence must be hourly, daily, or weekly")
		return
	}
	in := store.UpdateAlertInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		AlertID:       r.PathValue("id"),
		Name:          req.Name,
		Comparison:    req.Comparison,
		Threshold:     req.Threshold,
		Cadence:       req.Cadence,
		Enabled:       req.Enabled,
		CorrelationID: logging.CorrelationID(r.Context()),
	}
	if req.Recipients != nil {
		rec := normalizeRecipients(*req.Recipients)
		in.Recipients = &rec
	}
	alert, err := s.store.UpdateAlert(r.Context(), in)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no alert with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "update alert", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"alert": alert})
}

func (s *Server) handleDeleteAlert(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	err := s.store.DeleteAlert(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no alert with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "delete alert", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// handleRunAlert evaluates one alert immediately (a "test now" / manual check),
// recording an event if it breaches, under the caller's tenant scope.
func (s *Server) handleRunAlert(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID
	alert, err := s.store.AlertByID(r.Context(), orgID, userID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no alert with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "load alert", err)
		return
	}
	outcome := s.evaluateAlert(r.Context(), store.DueAlert{
		ID: alert.ID, OrgID: orgID, ActorUserID: userID, MetricID: alert.MetricID,
		Name: alert.Name, Comparison: alert.Comparison, Threshold: alert.Threshold,
		Cadence: alert.Cadence, Recipients: alert.Recipients,
	})
	if outcome.err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "error", "error": outcome.err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "evaluated", "breached": outcome.breached, "value": outcome.value,
		"message": outcome.message, "new_event": outcome.newEvent,
	})
}

// --- Inbox ---------------------------------------------------------------

func (s *Server) handleListAlertEvents(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID
	events, err := s.store.ListAlertEvents(r.Context(), orgID, userID, parseLimit(r, 100))
	if err != nil {
		s.internalError(w, r, "list alert events", err)
		return
	}
	if events == nil {
		events = []store.AlertEvent{}
	}
	open, _ := s.store.UnacknowledgedCount(r.Context(), orgID, userID)
	writeJSON(w, http.StatusOK, map[string]any{"events": events, "unacknowledged": open})
}

func (s *Server) handleAcknowledgeEvent(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	err := s.store.AcknowledgeEvent(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no alert event with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "acknowledge event", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "acknowledged"})
}

// --- Shared evaluation (used by the scheduler and the manual-run endpoint) ---

type alertOutcome struct {
	breached bool
	value    *float64
	message  string
	newEvent bool
	err      error
}

// evaluateAlert resolves the alert's metric to its current value, tests the
// threshold, and records the outcome idempotently. A metric that fails to resolve
// defers the alert (logged) rather than inventing a value (spec §10).
func (s *Server) evaluateAlert(ctx context.Context, due store.DueAlert) alertOutcome {
	next := nextRun(due.Cadence, time.Now().UTC())

	reading, err := s.resolveMetric(ctx, due.OrgID, due.ActorUserID, due.MetricID, semantic.Request{})
	if err != nil || reading.Scalar == nil {
		reason := "metric did not resolve to a single value"
		if err != nil {
			reason = err.Error()
		}
		_ = s.store.DeferAlert(ctx, due.OrgID, due.ActorUserID, due.ID, next, reason)
		return alertOutcome{err: fmt.Errorf("%s", reason)}
	}

	value := *reading.Scalar
	breached := breaches(value, due.Threshold, due.Comparison)
	if !breached {
		_ = s.store.AdvanceAlert(ctx, due.OrgID, due.ActorUserID, due.ID, &value, next)
		return alertOutcome{breached: false, value: &value}
	}

	msg := fmt.Sprintf("%s is %s (%s %g)", reading.DisplayName,
		formatMetricValue(&value, reading.Format, reading.Unit),
		comparisonLabel(due.Comparison), due.Threshold)
	created, err := s.store.RecordEvaluation(ctx, store.RecordEvaluationInput{
		OrgID: due.OrgID, ActorUserID: due.ActorUserID, AlertID: due.ID, AlertName: due.Name,
		PeriodKey: periodKey(due.Cadence, time.Now().UTC()), Status: "breach",
		Value: &value, Threshold: due.Threshold, Comparison: due.Comparison,
		Message: msg, NextRunAt: next,
		// Deliver (Phase 17): email the recipients, atomically with the event.
		Recipients: due.Recipients, Link: s.cfg.AppBaseURL + "/alerts",
	})
	if err != nil {
		return alertOutcome{err: err}
	}
	if created {
		s.logger.InfoContext(ctx, "alert breach",
			"alert_id", due.ID, "org", due.OrgID, "value", value,
			"threshold", due.Threshold, "recipients", len(due.Recipients))
		// Best-effort Slack/Teams webhook (Phase 17). Email above is the durable
		// channel; this is a fire-and-forget convenience, so a failure is logged
		// and never affects the recorded event or the sweep.
		if org, oerr := s.store.OrganizationByID(ctx, due.OrgID, due.ActorUserID); oerr == nil {
			s.postAlertWebhook(ctx, org.AlertWebhookURL, fmt.Sprintf("🔔 *%s* — %s", due.Name, msg))
		}
	}
	return alertOutcome{breached: true, value: &value, message: msg, newEvent: created}
}

// periodKey buckets evaluations so one breach per period is recorded (idempotency).
func periodKey(cadence string, now time.Time) string {
	switch cadence {
	case "hourly":
		return now.Format("2006-01-02T15")
	case "weekly":
		y, wk := now.ISOWeek()
		return fmt.Sprintf("%d-W%02d", y, wk)
	default: // daily
		return now.Format("2006-01-02")
	}
}

// nextRun schedules the next evaluation after the current cadence bucket.
func nextRun(cadence string, now time.Time) time.Time {
	switch cadence {
	case "hourly":
		return now.Add(time.Hour)
	case "weekly":
		return now.Add(7 * 24 * time.Hour)
	default:
		return now.Add(24 * time.Hour)
	}
}

// postAlertWebhook POSTs a Slack/Teams-compatible {"text": ...} message to an
// org's configured incoming webhook. Best-effort: an empty URL is a no-op and any
// failure is logged, never returned — email is the durable channel.
//
// shortcut: SSRF is bounded only by requiring https, so a malicious admin could
// still target an internal https host (the response is never surfaced, so this
// leaks only the alert text). Block private/link-local hosts and cap redirects
// before exposing webhook config to non-admins.
func (s *Server) postAlertWebhook(ctx context.Context, rawURL, text string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	if u, err := url.Parse(rawURL); err != nil || u.Scheme != "https" || u.Host == "" {
		s.logger.WarnContext(ctx, "alert webhook skipped: url must be a valid https URL", "error", err)
		return
	}
	body, _ := json.Marshal(map[string]string{"text": text})
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		s.logger.WarnContext(ctx, "alert webhook build failed", "error", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.logger.WarnContext(ctx, "alert webhook delivery failed", "error", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		s.logger.WarnContext(ctx, "alert webhook non-2xx response", "status", resp.StatusCode)
	}
}

func normalizeRecipients(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, e := range in {
		e = strings.TrimSpace(strings.ToLower(e))
		if e == "" || seen[e] {
			continue
		}
		seen[e] = true
		out = append(out, e)
	}
	return out
}
