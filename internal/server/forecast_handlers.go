package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/semantic"
	"github.com/business-lens/business-lens/internal/store"
)

// Phase 11: Forecasting & what-if handlers (docs/implementation_plan.md Phase 11;
// spec §3.F, §10). They manage saved forecast definitions, run an ad-hoc what-if
// simulation (no storage), generate stored snapshots, and expose forecast-vs-actual
// accuracy. Every projection is an estimate the UI labels as such — never a fact.

var validForecastGrains = map[string]bool{
	"day": true, "week": true, "month": true, "quarter": true, "year": true,
}
var validForecastCadences = map[string]bool{
	"manual": true, "daily": true, "weekly": true, "monthly": true,
}

// forecastableMetric loads a metric and verifies it can be forecast: it must exist
// for the tenant, be published, have a dataset, and be time-aware (a time column).
// Nothing is forecast for a metric that cannot responsibly produce a series.
func (s *Server) forecastableMetric(w http.ResponseWriter, r *http.Request, metricID string) (store.Metric, bool) {
	caller := callerFromContext(r.Context())
	m, err := s.store.MetricByID(r.Context(), caller.Session.OrganizationID, caller.User.ID, metricID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "invalid_request", "no metric with that id")
		return store.Metric{}, false
	}
	if err != nil {
		s.internalError(w, r, "load metric", err)
		return store.Metric{}, false
	}
	if m.Status != "published" {
		writeError(w, http.StatusBadRequest, "invalid_request", "only a published metric can be forecast")
		return store.Metric{}, false
	}
	var def semantic.Definition
	if json.Unmarshal(m.Definition, &def) != nil || strings.TrimSpace(def.TimeColumn) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"this metric is not time-aware (it has no time column), so it cannot be forecast")
		return store.Metric{}, false
	}
	return m, true
}

func (s *Server) handleListForecasts(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	forecasts, err := s.store.ListForecasts(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list forecasts", err)
		return
	}
	if forecasts == nil {
		forecasts = []store.Forecast{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"forecasts": forecasts})
}

// handleGetForecast returns a forecast with its latest snapshot and accuracy track
// record, so the detail view shows the projection and how it has fared.
func (s *Server) handleGetForecast(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID
	f, err := s.store.ForecastByID(r.Context(), orgID, userID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no forecast with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "get forecast", err)
		return
	}

	out := map[string]any{"forecast": f}
	if run, err := s.store.LatestForecastRun(r.Context(), orgID, userID, f.ID); err == nil {
		out["latest_run"] = run
	}
	if acc, err := s.forecastAccuracy(r.Context(), orgID, userID, f); err == nil {
		out["accuracy"] = acc
	}
	if runs, err := s.store.ListForecastRuns(r.Context(), orgID, userID, f.ID, 20); err == nil {
		out["runs"] = runs
	}
	writeJSON(w, http.StatusOK, out)
}

type forecastRequest struct {
	MetricID      string  `json:"metric_id"`
	Name          string  `json:"name"`
	Description   string  `json:"description"`
	Grain         string  `json:"grain"`
	Horizon       int     `json:"horizon"`
	Confidence    float64 `json:"confidence"`
	AdjustmentPct float64 `json:"adjustment_pct"`
	Cadence       string  `json:"cadence"`
}

// normalizeForecastParams clamps/defaults the projection parameters so a request can
// never ask for an unbounded or nonsensical forecast.
func normalizeForecastParams(grain string, horizon int, confidence float64) (string, int, float64, bool) {
	if grain == "" {
		grain = "month"
	}
	if !validForecastGrains[grain] {
		return "", 0, 0, false
	}
	if horizon <= 0 {
		horizon = 6
	}
	if horizon > 36 {
		horizon = 36
	}
	if !(confidence > 0 && confidence < 1) {
		confidence = 0.80
	}
	return grain, horizon, confidence, true
}

func (s *Server) handleCreateForecast(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req forecastRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	m, ok := s.forecastableMetric(w, r, strings.TrimSpace(req.MetricID))
	if !ok {
		return
	}
	grain, horizon, confidence, ok := normalizeForecastParams(req.Grain, req.Horizon, req.Confidence)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "grain must be day, week, month, quarter, or year")
		return
	}
	if req.Cadence == "" {
		req.Cadence = "manual"
	}
	if !validForecastCadences[req.Cadence] {
		writeError(w, http.StatusBadRequest, "invalid_request", "cadence must be manual, daily, weekly, or monthly")
		return
	}

	in := store.CreateForecastInput{
		OrgID: caller.Session.OrganizationID, ActorUserID: caller.User.ID,
		MetricID: m.ID, Name: req.Name, Description: strings.TrimSpace(req.Description),
		Grain: grain, Horizon: horizon, Confidence: confidence, AdjustmentPct: req.AdjustmentPct,
		Cadence: req.Cadence, CorrelationID: logging.CorrelationID(r.Context()),
	}
	if req.Cadence != "manual" {
		now := time.Now().UTC()
		in.NextRunAt = &now
	}
	f, err := s.store.CreateForecast(r.Context(), in)
	if err != nil {
		s.internalError(w, r, "create forecast", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"forecast": f})
}

type updateForecastRequest struct {
	Name          *string  `json:"name"`
	Description   *string  `json:"description"`
	Grain         *string  `json:"grain"`
	Horizon       *int     `json:"horizon"`
	Confidence    *float64 `json:"confidence"`
	AdjustmentPct *float64 `json:"adjustment_pct"`
	Cadence       *string  `json:"cadence"`
	Enabled       *bool    `json:"enabled"`
}

func (s *Server) handleUpdateForecast(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req updateForecastRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	in := store.UpdateForecastInput{
		OrgID: caller.Session.OrganizationID, ActorUserID: caller.User.ID,
		ForecastID: r.PathValue("id"), Name: req.Name, Description: req.Description,
		AdjustmentPct: req.AdjustmentPct, Enabled: req.Enabled,
		CorrelationID: logging.CorrelationID(r.Context()),
	}
	if req.Grain != nil {
		if !validForecastGrains[*req.Grain] {
			writeError(w, http.StatusBadRequest, "invalid_request", "invalid grain")
			return
		}
		in.Grain = req.Grain
	}
	if req.Horizon != nil {
		h := *req.Horizon
		if h <= 0 || h > 36 {
			writeError(w, http.StatusBadRequest, "invalid_request", "horizon must be between 1 and 36")
			return
		}
		in.Horizon = &h
	}
	if req.Confidence != nil {
		if !(*req.Confidence > 0 && *req.Confidence < 1) {
			writeError(w, http.StatusBadRequest, "invalid_request", "confidence must be between 0 and 1")
			return
		}
		in.Confidence = req.Confidence
	}
	if req.Cadence != nil {
		if !validForecastCadences[*req.Cadence] {
			writeError(w, http.StatusBadRequest, "invalid_request", "invalid cadence")
			return
		}
		in.Cadence = req.Cadence
		if *req.Cadence == "manual" {
			in.ClearNextRun = true
		} else {
			now := time.Now().UTC()
			in.NextRunAt = &now
		}
	}
	f, err := s.store.UpdateForecast(r.Context(), in)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no forecast with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "update forecast", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"forecast": f})
}

func (s *Server) handleDeleteForecast(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	err := s.store.DeleteForecast(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no forecast with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "delete forecast", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

type previewRequest struct {
	MetricID      string  `json:"metric_id"`
	Grain         string  `json:"grain"`
	Horizon       int     `json:"horizon"`
	Confidence    float64 `json:"confidence"`
	AdjustmentPct float64 `json:"adjustment_pct"`
}

// handlePreviewForecast runs an ad-hoc what-if projection without storing it — the
// interactive "adjust an assumption and simulate" path (spec §3.F). It is read-only.
func (s *Server) handlePreviewForecast(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req previewRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	m, ok := s.forecastableMetric(w, r, strings.TrimSpace(req.MetricID))
	if !ok {
		return
	}
	grain, horizon, confidence, ok := normalizeForecastParams(req.Grain, req.Horizon, req.Confidence)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid grain")
		return
	}
	build, err := s.buildForecast(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		m.ID, grain, horizon, confidence, req.AdjustmentPct)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "error", "error": err.Error()})
		return
	}
	_ = s.store.RecordAudit(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		"forecast.preview", "metric", m.ID, logging.CorrelationID(r.Context()),
		map[string]any{"grain": grain, "horizon": horizon, "adjustment_pct": req.AdjustmentPct})
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "forecast": build.Content})
}

// handleRunForecast generates and stores a fresh snapshot of a saved forecast now.
func (s *Server) handleRunForecast(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	run, _, err := s.generateForecastRun(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), true, logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no forecast with that id")
		return
	}
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "error", "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "generated", "run": run})
}
