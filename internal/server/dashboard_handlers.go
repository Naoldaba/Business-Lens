package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/semantic"
	"github.com/business-lens/business-lens/internal/store"
)

// Phase 7: dashboards (create & share) (docs/implementation_plan.md Phase 7;
// spec §3.C, §7.7). A dashboard assembles tiles — saved analyses or governed
// metrics — into a shareable board. Metric tiles resolve live through the
// semantic layer at view time, so a board shows one governed meaning per metric
// and never exposes data the viewer's tenant cannot already see (spec §4, §10).

// --- Dashboards ----------------------------------------------------------

func (s *Server) handleListDashboards(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	dashboards, err := s.store.ListDashboards(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list dashboards", err)
		return
	}
	if dashboards == nil {
		dashboards = []store.Dashboard{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"dashboards": dashboards})
}

type dashboardRequest struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Visibility  string          `json:"visibility"`
	Filters     json.RawMessage `json:"filters"`
}

func (s *Server) handleCreateDashboard(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req dashboardRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	if req.Visibility != "" && req.Visibility != "private" && req.Visibility != "org" {
		writeError(w, http.StatusBadRequest, "invalid_request", "visibility must be private or org")
		return
	}
	d, err := s.store.CreateDashboard(r.Context(), store.CreateDashboardInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		Name:          req.Name,
		Description:   strings.TrimSpace(req.Description),
		Visibility:    req.Visibility,
		Filters:       req.Filters,
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if err != nil {
		s.internalError(w, r, "create dashboard", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"dashboard": d})
}

func (s *Server) handleGetDashboard(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID
	d, tiles, err := s.store.DashboardByID(r.Context(), orgID, userID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no dashboard with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "get dashboard", err)
		return
	}
	// A board-level time range (Phase 10 cross-filter) applies to every metric
	// tile, so one control reframes the whole dashboard.
	win := boardWindow(d.Filters)
	// Enrich each tile with its resolved data so the board renders in one round
	// trip. Business rows are produced here (Go plane) under the caller's scope.
	enriched := make([]map[string]any, 0, len(tiles))
	for _, t := range tiles {
		enriched = append(enriched, s.enrichTile(r.Context(), orgID, userID, t, win))
	}
	writeJSON(w, http.StatusOK, map[string]any{"dashboard": d, "tiles": enriched})
}

func (s *Server) handleUpdateDashboard(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req dashboardRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	in := store.UpdateDashboardInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		DashboardID:   r.PathValue("id"),
		Filters:       req.Filters,
		CorrelationID: logging.CorrelationID(r.Context()),
	}
	if req.Name != "" {
		n := strings.TrimSpace(req.Name)
		in.Name = &n
	}
	if req.Description != "" {
		in.Description = &req.Description
	}
	if req.Visibility != "" {
		if req.Visibility != "private" && req.Visibility != "org" {
			writeError(w, http.StatusBadRequest, "invalid_request", "visibility must be private or org")
			return
		}
		in.Visibility = &req.Visibility
	}
	d, err := s.store.UpdateDashboard(r.Context(), in)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no dashboard with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "update dashboard", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dashboard": d})
}

func (s *Server) handleDeleteDashboard(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	err := s.store.DeleteDashboard(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no dashboard with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "delete dashboard", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleDuplicateDashboard(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	d, err := s.store.DuplicateDashboard(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no dashboard with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "duplicate dashboard", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"dashboard": d})
}

// --- Tiles ---------------------------------------------------------------

type tileRequest struct {
	TileType   string          `json:"tile_type"`
	Title      string          `json:"title"`
	Subtitle   string          `json:"subtitle"`
	Width      string          `json:"width"`
	MetricID   string          `json:"metric_id"`
	AnalysisID string          `json:"analysis_id"`
	Config     json.RawMessage `json:"config"`
}

var validTileTypes = map[string]bool{
	"kpi": true, "chart": true, "table": true, "analysis": true, "summary": true,
}
var validTileWidths = map[string]bool{"third": true, "half": true, "full": true}

func (s *Server) handleAddTile(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req tileRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !validTileTypes[req.TileType] {
		writeError(w, http.StatusBadRequest, "invalid_request", "tile_type must be kpi, chart, table, analysis, or summary")
		return
	}
	if req.Width != "" && !validTileWidths[req.Width] {
		writeError(w, http.StatusBadRequest, "invalid_request", "width must be third, half, or full")
		return
	}
	// A metric/analysis tile must reference its governed object.
	switch req.TileType {
	case "kpi", "chart", "table":
		if strings.TrimSpace(req.MetricID) == "" {
			writeError(w, http.StatusBadRequest, "invalid_request", "a metric tile requires metric_id")
			return
		}
	case "analysis":
		if strings.TrimSpace(req.AnalysisID) == "" {
			writeError(w, http.StatusBadRequest, "invalid_request", "an analysis tile requires analysis_id")
			return
		}
	}
	tile, err := s.store.AddTile(r.Context(), store.AddTileInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		DashboardID:   r.PathValue("id"),
		TileType:      req.TileType,
		Title:         strings.TrimSpace(req.Title),
		Subtitle:      strings.TrimSpace(req.Subtitle),
		Width:         req.Width,
		MetricID:      strings.TrimSpace(req.MetricID),
		AnalysisID:    strings.TrimSpace(req.AnalysisID),
		Config:        req.Config,
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no dashboard with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "add tile", err)
		return
	}
	enriched := s.enrichTile(r.Context(), caller.Session.OrganizationID, caller.User.ID, tile, tileWindow{})
	writeJSON(w, http.StatusCreated, map[string]any{"tile": enriched})
}

type updateTileRequest struct {
	Title    *string         `json:"title"`
	Subtitle *string         `json:"subtitle"`
	Width    *string         `json:"width"`
	Config   json.RawMessage `json:"config"`
}

func (s *Server) handleUpdateTile(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req updateTileRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Width != nil && !validTileWidths[*req.Width] {
		writeError(w, http.StatusBadRequest, "invalid_request", "width must be third, half, or full")
		return
	}
	err := s.store.UpdateTile(r.Context(), store.UpdateTileInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		DashboardID:   r.PathValue("id"),
		TileID:        r.PathValue("tileID"),
		Title:         req.Title,
		Subtitle:      req.Subtitle,
		Width:         req.Width,
		Config:        req.Config,
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no tile with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "update tile", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}

func (s *Server) handleDeleteTile(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	err := s.store.DeleteTile(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), r.PathValue("tileID"), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no tile with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "delete tile", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

type reorderRequest struct {
	TileIDs []string `json:"tile_ids"`
}

func (s *Server) handleReorderTiles(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req reorderRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	err := s.store.ReorderTiles(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), req.TileIDs, logging.CorrelationID(r.Context()))
	if err != nil {
		s.internalError(w, r, "reorder tiles", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "reordered"})
}

// --- Tile data resolution ------------------------------------------------

type tileConfig struct {
	ChartType string   `json:"chart_type"`
	TimeGrain string   `json:"time_grain"`
	GroupBy   []string `json:"group_by"`
}

// tileWindow is the board-level time range (Phase 10 cross-filter) applied to
// metric tiles. Zero value means "all time" (no window).
type tileWindow struct {
	From  time.Time
	To    time.Time
	Has   bool
	Label string
}

// boardWindow derives a tileWindow from a dashboard's filters JSON. The filter
// shape is {"time_range":"last_90d"|"last_30d"|"last_6m"|"last_12m"|"ytd"|"all"}.
func boardWindow(filters json.RawMessage) tileWindow {
	if len(filters) == 0 {
		return tileWindow{}
	}
	var f struct {
		TimeRange string `json:"time_range"`
	}
	if json.Unmarshal(filters, &f) != nil || f.TimeRange == "" || f.TimeRange == "all" {
		return tileWindow{}
	}
	now := time.Now().UTC()
	to := now
	var from time.Time
	switch f.TimeRange {
	case "last_30d":
		from = now.AddDate(0, 0, -30)
	case "last_90d":
		from = now.AddDate(0, 0, -90)
	case "last_6m":
		from = now.AddDate(0, -6, 0)
	case "last_12m":
		from = now.AddDate(0, -12, 0)
	case "ytd":
		from = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	default:
		return tileWindow{}
	}
	return tileWindow{From: from, To: to, Has: true, Label: f.TimeRange}
}

// enrichTile attaches a tile's resolved data: an AnalystResult-shaped envelope
// for metric/analysis tiles (so the web reuses the Phase 5 result renderer), the
// latest weekly summary for a summary tile, or an honest error when the governed
// object no longer resolves — never an invented value (spec §10).
func (s *Server) enrichTile(ctx context.Context, orgID, userID string, t store.DashboardTile, win tileWindow) map[string]any {
	out := map[string]any{
		"id": t.ID, "seq": t.Seq, "tile_type": t.TileType, "title": t.Title,
		"subtitle": t.Subtitle, "width": t.Width, "metric_id": t.MetricID,
		"metric_key": t.MetricKey, "analysis_id": t.AnalysisID, "config": t.Config,
	}

	switch t.TileType {
	case "summary":
		if ws, err := s.store.LatestWeeklySummary(ctx, orgID, userID); err == nil {
			out["data"] = map[string]any{
				"headline": ws.Headline, "summary": ws.Summary,
				"period_start": ws.PeriodStart, "period_end": ws.PeriodEnd,
			}
		}
		return out

	case "analysis":
		if t.AnalysisID == "" {
			out["data"] = tileError("This tile's saved analysis is no longer available.")
			return out
		}
		a, err := s.store.SavedAnalysisByID(ctx, orgID, userID, t.AnalysisID)
		if err != nil {
			out["data"] = tileError("This tile's saved analysis is no longer available.")
			return out
		}
		var result map[string]any
		if json.Unmarshal(a.Result, &result) == nil {
			out["data"] = result
		}
		return out

	default: // kpi | chart | table — resolve the metric live
		if t.MetricID == "" {
			out["data"] = tileError("This tile's metric is no longer available.")
			return out
		}
		out["data"] = s.resolveMetricTile(ctx, orgID, userID, t, win)
		return out
	}
}

// resolveMetricTile compiles and runs the tile's metric with the request its
// config implies (a grain → a time series, a group-by → a breakdown, neither → a
// KPI) and returns an AnalystResult-shaped envelope.
func (s *Server) resolveMetricTile(ctx context.Context, orgID, userID string, t store.DashboardTile, win tileWindow) map[string]any {
	var cfg tileConfig
	if len(t.Config) > 0 {
		_ = json.Unmarshal(t.Config, &cfg)
	}

	req := semantic.Request{}
	chart := cfg.ChartType
	switch t.TileType {
	case "chart":
		if cfg.TimeGrain != "" {
			req.TimeGrain = cfg.TimeGrain
		}
		if len(cfg.GroupBy) > 0 {
			req.GroupBy = cfg.GroupBy
			req.OrderDesc = true
		}
		if chart == "" {
			if req.TimeGrain != "" {
				chart = "line"
			} else {
				chart = "bar"
			}
		}
	case "table":
		if len(cfg.GroupBy) > 0 {
			req.GroupBy = cfg.GroupBy
			req.OrderDesc = true
		}
		chart = "table"
	default: // kpi
		chart = "kpi"
	}

	// Apply the board-level time window (Phase 10 cross-filter). If the metric has
	// no time column, Compile rejects the range — fall back to the unwindowed
	// resolution so one non-time metric never blanks the whole board.
	if win.Has {
		req.From = win.From
		req.To = win.To
	}
	reading, err := s.resolveMetric(ctx, orgID, userID, t.MetricID, req)
	if err != nil && win.Has {
		req.From, req.To = nil, nil
		reading, err = s.resolveMetric(ctx, orgID, userID, t.MetricID, req)
	}
	if err != nil {
		return tileError("This metric could not be resolved: " + err.Error())
	}

	title := t.Title
	if title == "" {
		title = reading.DisplayName
	}
	return map[string]any{
		"status":       "answer",
		"title":        title,
		"chart_type":   chart,
		"columns":      reading.Columns,
		"rows":         reading.Rows,
		"row_count":    len(reading.Rows),
		"sql":          reading.SQL,
		"metrics_used": []string{reading.MetricKey},
	}
}

func tileError(msg string) map[string]any {
	return map[string]any{"status": "error", "error": msg}
}
