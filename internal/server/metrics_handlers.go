package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/semantic"
	"github.com/business-lens/business-lens/internal/store"
)

// Phase 3: the governed semantic layer. These handlers let analysts/admins
// define metrics once and everyone resolve them identically. Reads require
// metrics.read; defining/editing requires metrics.manage.

// --- Metrics -------------------------------------------------------------

func (s *Server) handleListMetrics(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	metrics, err := s.store.ListMetrics(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list metrics", err)
		return
	}
	if metrics == nil {
		metrics = []store.Metric{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"metrics": metrics})
}

func (s *Server) handleGetMetric(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID
	metricID := r.PathValue("id")

	metric, err := s.store.MetricByID(r.Context(), orgID, userID, metricID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no metric with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "get metric", err)
		return
	}
	versions, err := s.store.MetricVersions(r.Context(), orgID, userID, metricID)
	if err != nil {
		s.internalError(w, r, "metric versions", err)
		return
	}
	if versions == nil {
		versions = []store.MetricVersion{}
	}

	// Resolved SQL preview: the single compiled form every surface would run.
	// Best-effort — a metric without a base dataset simply has no preview.
	preview, previewErr := s.compileMetricPreview(r, orgID, userID, metricID)

	resp := map[string]any{"metric": metric, "versions": versions}
	if previewErr == "" {
		resp["resolved_sql"] = preview
	} else {
		resp["resolved_sql_error"] = previewErr
	}
	writeJSON(w, http.StatusOK, resp)
}

// compileMetricPreview resolves and compiles a metric to its canonical SQL,
// proving "one meaning per metric": this is the exact query the analyst and
// dashboards would run. Returns ("", "") when there is nothing to preview.
func (s *Server) compileMetricPreview(r *http.Request, orgID, userID, metricID string) (string, string) {
	res, err := s.store.MetricResolutionByID(r.Context(), orgID, userID, metricID)
	if errors.Is(err, store.ErrNotFound) {
		return "", "metric has no base dataset to resolve against yet"
	}
	if err != nil {
		return "", "could not resolve base dataset"
	}
	var def semantic.Definition
	if err := json.Unmarshal(res.Metric.Definition, &def); err != nil {
		return "", "stored definition is not valid"
	}
	src := semantic.Source{Ref: sourceRef(res), Columns: res.Columns}
	req := semantic.Request{}
	if def.TimeColumn != "" {
		req.TimeGrain = "month"
	}
	compiled, err := semantic.Compile(def, src, req)
	if err != nil {
		return "", err.Error()
	}
	return compiled.SQL, ""
}

// sourceRef builds the SQL table reference for a resolved metric: a quoted
// schema.table for a database dataset, or the file's table name (which the
// analyst materializes as a CTE) for an imported file.
func sourceRef(res store.MetricResolution) string {
	if res.DatasetKind == "file" {
		return quoteIdent(res.TableName)
	}
	schema := res.SchemaName
	if schema == "" {
		schema = "public"
	}
	return quoteIdent(schema) + "." + quoteIdent(res.TableName)
}

type metricRequest struct {
	MetricKey   string          `json:"metric_key"`
	DisplayName string          `json:"display_name"`
	Description string          `json:"description"`
	DatasetID   string          `json:"dataset_id"`
	Definition  json.RawMessage `json:"definition"`
	Status      string          `json:"status"`
	ChangeNote  string          `json:"change_note"`
	Synonyms    []string        `json:"synonyms"`
}

var metricKeyPattern = func(s string) bool {
	if s == "" || len(s) > 60 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

func (s *Server) handleCreateMetric(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req metricRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.MetricKey = strings.TrimSpace(req.MetricKey)
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	if !metricKeyPattern(req.MetricKey) {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"metric_key must be lowercase letters, digits, and underscores (≤60 chars)")
		return
	}
	if req.DisplayName == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "display_name is required")
		return
	}
	if !s.validateDefinition(w, req.Definition) {
		return
	}
	if req.Status != "" && req.Status != "draft" && req.Status != "published" {
		writeError(w, http.StatusBadRequest, "invalid_request", "status must be draft or published")
		return
	}

	metric, err := s.store.CreateMetric(r.Context(), store.CreateMetricInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		MetricKey:     req.MetricKey,
		DisplayName:   req.DisplayName,
		Description:   req.Description,
		DatasetID:     req.DatasetID,
		Definition:    req.Definition,
		Status:        req.Status,
		ChangeNote:    req.ChangeNote,
		Synonyms:      req.Synonyms,
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, "create metric", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"metric": metric})
}

func (s *Server) handleUpdateMetric(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req metricRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	in := store.UpdateMetricInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		MetricID:      r.PathValue("id"),
		ChangeNote:    req.ChangeNote,
		CorrelationID: logging.CorrelationID(r.Context()),
	}
	if req.DisplayName != "" {
		dn := strings.TrimSpace(req.DisplayName)
		in.DisplayName = &dn
	}
	if req.Description != "" {
		in.Description = &req.Description
	}
	if req.DatasetID != "" {
		in.DatasetID = &req.DatasetID
	}
	if len(req.Definition) > 0 && string(req.Definition) != "null" {
		if !s.validateDefinition(w, req.Definition) {
			return
		}
		in.Definition = req.Definition
	}
	if req.Synonyms != nil {
		in.Synonyms = &req.Synonyms
	}

	metric, err := s.store.UpdateMetric(r.Context(), in)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no metric with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "update metric", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"metric": metric})
}

func (s *Server) handleSetMetricStatus(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var body struct {
		Status string `json:"status"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Status != "published" && body.Status != "draft" && body.Status != "archived" {
		writeError(w, http.StatusBadRequest, "invalid_request", "status must be draft, published, or archived")
		return
	}
	metric, err := s.store.SetMetricStatus(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), body.Status, logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no metric with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "set metric status", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"metric": metric})
}

func (s *Server) handleRevertMetric(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var body struct {
		Version int `json:"version"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Version < 1 {
		writeError(w, http.StatusBadRequest, "invalid_request", "version must be a positive integer")
		return
	}
	metric, err := s.store.RevertMetric(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), body.Version, logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no such metric or version")
		return
	}
	if err != nil {
		s.internalError(w, r, "revert metric", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"metric": metric})
}

func (s *Server) handleDeleteMetric(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	err := s.store.DeleteMetric(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no metric with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "delete metric", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// validateDefinition parses and validates the metric definition language,
// writing a 400 and returning false on any problem. Never invent data: a
// malformed definition is rejected with a clear reason (spec §10).
func (s *Server) validateDefinition(w http.ResponseWriter, raw json.RawMessage) bool {
	if len(raw) == 0 || string(raw) == "null" {
		writeError(w, http.StatusBadRequest, "invalid_request", "definition is required")
		return false
	}
	var def semantic.Definition
	if err := json.Unmarshal(raw, &def); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_definition", "definition is not valid JSON: "+err.Error())
		return false
	}
	if err := def.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_definition", err.Error())
		return false
	}
	return true
}

// --- Dimensions ----------------------------------------------------------

func (s *Server) handleListDimensions(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	dims, err := s.store.ListDimensions(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list dimensions", err)
		return
	}
	if dims == nil {
		dims = []store.Dimension{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"dimensions": dims})
}

func (s *Server) handleCreateDimension(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req struct {
		DimensionKey string `json:"dimension_key"`
		DisplayName  string `json:"display_name"`
		Description  string `json:"description"`
		DatasetID    string `json:"dataset_id"`
		ColumnName   string `json:"column_name"`
		DataType     string `json:"data_type"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.DimensionKey = strings.TrimSpace(req.DimensionKey)
	if !metricKeyPattern(req.DimensionKey) {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"dimension_key must be lowercase letters, digits, and underscores (≤60 chars)")
		return
	}
	if strings.TrimSpace(req.DisplayName) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "display_name is required")
		return
	}
	dim, err := s.store.CreateDimension(r.Context(), store.CreateDimensionInput{
		OrgID: caller.Session.OrganizationID, ActorUserID: caller.User.ID,
		DimensionKey: req.DimensionKey, DisplayName: strings.TrimSpace(req.DisplayName),
		Description: req.Description, DatasetID: req.DatasetID, ColumnName: req.ColumnName,
		DataType: req.DataType, CorrelationID: logging.CorrelationID(r.Context()),
	})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, "create dimension", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"dimension": dim})
}

// --- Glossary ------------------------------------------------------------

func (s *Server) handleListGlossary(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	terms, err := s.store.ListGlossary(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list glossary", err)
		return
	}
	if terms == nil {
		terms = []store.GlossaryTerm{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"terms": terms})
}

func (s *Server) handleCreateGlossaryTerm(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req struct {
		Term       string `json:"term"`
		Definition string `json:"definition"`
		MetricID   string `json:"metric_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Term = strings.TrimSpace(req.Term)
	if req.Term == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "term is required")
		return
	}
	term, err := s.store.CreateGlossaryTerm(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		req.Term, req.Definition, req.MetricID, logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, "create glossary term", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"term": term})
}

// --- Resolution ----------------------------------------------------------

// handleResolveTerm maps a natural-language phrase to governed meanings.
func (s *Server) handleResolveTerm(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	phrase := r.URL.Query().Get("q")
	candidates, err := s.store.ResolveTerm(r.Context(), caller.Session.OrganizationID, caller.User.ID, phrase)
	if err != nil {
		s.internalError(w, r, "resolve term", err)
		return
	}
	if candidates == nil {
		candidates = []store.TermResolution{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"phrase": phrase, "candidates": candidates})
}

// parseLimit is a small shared helper for optional ?limit= query params.
func parseLimit(r *http.Request, def int) int {
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}
