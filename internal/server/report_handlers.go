package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/store"
)

// Phase 10: Reports Center handlers (docs/implementation_plan.md Phase 10; spec
// §3.G). They manage report definitions, generate runs on demand, serve the run
// history, and expose built-in templates (executive / department / operational).

var validReportTypes = map[string]bool{
	"executive": true, "department": true, "operational": true, "custom": true,
}
var validReportCadences = map[string]bool{
	"manual": true, "daily": true, "weekly": true, "monthly": true,
}
var validSectionTypes = map[string]bool{
	"heading": true, "metric": true, "summary": true, "insights": true,
}

// normalizeSections validates and re-marshals the sections array. It rejects an
// unknown section type and a metric section with no metric_id.
func normalizeSections(raw json.RawMessage) ([]byte, error) {
	if len(raw) == 0 {
		return []byte("[]"), nil
	}
	var sections []reportSection
	if err := json.Unmarshal(raw, &sections); err != nil {
		return nil, errors.New("sections must be an array")
	}
	for _, s := range sections {
		if !validSectionTypes[s.Type] {
			return nil, errors.New("section type must be heading, metric, summary, or insights")
		}
		if s.Type == "metric" && strings.TrimSpace(s.MetricID) == "" {
			return nil, errors.New("a metric section requires metric_id")
		}
	}
	return json.Marshal(sections)
}

func (s *Server) handleListReports(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	reports, err := s.store.ListReports(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list reports", err)
		return
	}
	if reports == nil {
		reports = []store.Report{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"reports": reports})
}

type reportRequest struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	ReportType  string          `json:"report_type"`
	Cadence     string          `json:"cadence"`
	Sections    json.RawMessage `json:"sections"`
	Recipients  []string        `json:"recipients"`
}

func (s *Server) handleCreateReport(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req reportRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	if req.ReportType == "" {
		req.ReportType = "custom"
	}
	if !validReportTypes[req.ReportType] {
		writeError(w, http.StatusBadRequest, "invalid_request", "report_type must be executive, department, operational, or custom")
		return
	}
	if req.Cadence == "" {
		req.Cadence = "manual"
	}
	if !validReportCadences[req.Cadence] {
		writeError(w, http.StatusBadRequest, "invalid_request", "cadence must be manual, daily, weekly, or monthly")
		return
	}
	sections, err := normalizeSections(req.Sections)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	in := store.CreateReportInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		Name:          req.Name,
		Description:   strings.TrimSpace(req.Description),
		ReportType:    req.ReportType,
		Cadence:       req.Cadence,
		Sections:      sections,
		Recipients:    normalizeRecipients(req.Recipients),
		CorrelationID: logging.CorrelationID(r.Context()),
	}
	// A scheduled report is due at the next sweep.
	if req.Cadence != "manual" {
		now := time.Now().UTC()
		in.NextRunAt = &now
	}
	report, err := s.store.CreateReport(r.Context(), in)
	if err != nil {
		s.internalError(w, r, "create report", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"report": report})
}

type updateReportRequest struct {
	Name        *string         `json:"name"`
	Description *string         `json:"description"`
	ReportType  *string         `json:"report_type"`
	Cadence     *string         `json:"cadence"`
	Sections    json.RawMessage `json:"sections"`
	Recipients  *[]string       `json:"recipients"`
	Enabled     *bool           `json:"enabled"`
}

func (s *Server) handleUpdateReport(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req updateReportRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	in := store.UpdateReportInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		ReportID:      r.PathValue("id"),
		Name:          req.Name,
		Description:   req.Description,
		ReportType:    req.ReportType,
		Enabled:       req.Enabled,
		CorrelationID: logging.CorrelationID(r.Context()),
	}
	if req.ReportType != nil && !validReportTypes[*req.ReportType] {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid report_type")
		return
	}
	if req.Cadence != nil {
		if !validReportCadences[*req.Cadence] {
			writeError(w, http.StatusBadRequest, "invalid_request", "invalid cadence")
			return
		}
		in.Cadence = req.Cadence
		// Re-schedule (or clear scheduling for a manual report) when cadence changes.
		if *req.Cadence == "manual" {
			in.ClearNextRun = true
		} else {
			now := time.Now().UTC()
			in.NextRunAt = &now
		}
	}
	if req.Sections != nil {
		sections, err := normalizeSections(req.Sections)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		in.Sections = sections
	}
	if req.Recipients != nil {
		rec := normalizeRecipients(*req.Recipients)
		in.Recipients = &rec
	}
	report, err := s.store.UpdateReport(r.Context(), in)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no report with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "update report", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": report})
}

func (s *Server) handleDeleteReport(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	err := s.store.DeleteReport(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no report with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "delete report", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// handleRunReport generates a fresh snapshot of the report now.
func (s *Server) handleRunReport(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	run, _, err := s.generateReport(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), true, logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no report with that id")
		return
	}
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "error", "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "generated", "run": run})
}

func (s *Server) handleListReportRuns(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	runs, err := s.store.ListReportRuns(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		strings.TrimSpace(r.URL.Query().Get("report_id")), parseLimit(r, 50))
	if err != nil {
		s.internalError(w, r, "list report runs", err)
		return
	}
	if runs == nil {
		runs = []store.ReportRun{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Server) handleGetReportRun(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	run, err := s.store.ReportRunByID(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no report run with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "get report run", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run})
}

// reportTemplate is a built-in starting point for a report (spec §3.G: templates
// by department / executive). The sections it carries are governed-object
// references the author fills in; metric sections are added in the builder.
type reportTemplate struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	ReportType  string          `json:"report_type"`
	Cadence     string          `json:"cadence"`
	Sections    []reportSection `json:"sections"`
}

func (s *Server) handleReportTemplates(w http.ResponseWriter, _ *http.Request) {
	templates := []reportTemplate{
		{
			ID: "executive-weekly", Name: "Executive Weekly", ReportType: "executive", Cadence: "weekly",
			Description: "A leadership digest: the AI weekly summary, headline KPIs, and the week's open insights.",
			Sections: []reportSection{
				{Type: "heading", Title: "Executive summary"},
				{Type: "summary", Title: "AI weekly summary"},
				{Type: "heading", Title: "What changed"},
				{Type: "insights", Title: "Open insights this week"},
			},
		},
		{
			ID: "operational-daily", Name: "Operations Daily", ReportType: "operational", Cadence: "daily",
			Description: "A daily operational pulse: add your throughput / SLA metrics and the day's anomalies.",
			Sections: []reportSection{
				{Type: "heading", Title: "Yesterday at a glance"},
				{Type: "insights", Title: "Anomalies to review"},
			},
		},
		{
			ID: "department-monthly", Name: "Department Monthly", ReportType: "department", Cadence: "monthly",
			Description: "A monthly department review: trend charts for your metrics plus the month's insights.",
			Sections: []reportSection{
				{Type: "heading", Title: "Monthly review"},
				{Type: "insights", Title: "Notable movements"},
			},
		},
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": templates})
}
