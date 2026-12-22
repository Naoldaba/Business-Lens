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

// Phase 12: Proactive AI Analyst & Agents handlers (docs/implementation_plan.md
// Phase 12; spec §3.I, §10). They manage agent definitions, run agents on demand,
// serve the per-run activity log, and expose the approval inbox where a human
// authorizes (or rejects) the consequential actions an agent proposes. An agent
// never acts outward on its own — the approval gate is mandatory.

var validAgentTypes = map[string]bool{
	"monitoring": true, "briefing": true, "investigation": true,
}
var validAgentCadences = map[string]bool{
	"manual": true, "hourly": true, "daily": true, "weekly": true,
}

// agentConfigRequest is the scope/options the UI sends; it is marshalled into the
// agent's config JSON.
type agentConfigPayload struct {
	MetricIDs     []string `json:"metric_ids"`
	FocusMetricID string   `json:"focus_metric_id"`
	Recipients    []string `json:"recipients"`
}

func buildAgentConfig(p agentConfigPayload) ([]byte, error) {
	if p.MetricIDs == nil {
		p.MetricIDs = []string{}
	}
	p.Recipients = normalizeRecipients(p.Recipients)
	return json.Marshal(p)
}

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	agents, err := s.store.ListAgents(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list agents", err)
		return
	}
	if agents == nil {
		agents = []store.Agent{}
	}
	pending, _ := s.store.PendingApprovalCount(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	writeJSON(w, http.StatusOK, map[string]any{"agents": agents, "pending_approvals": pending})
}

func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID
	agent, err := s.store.AgentByID(r.Context(), orgID, userID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no agent with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "get agent", err)
		return
	}
	out := map[string]any{"agent": agent}
	if runs, err := s.store.ListAgentRuns(r.Context(), orgID, userID, agent.ID, 20); err == nil {
		if runs == nil {
			runs = []store.AgentRun{}
		}
		out["runs"] = runs
	}
	writeJSON(w, http.StatusOK, out)
}

type agentRequest struct {
	Name              string             `json:"name"`
	Description       string             `json:"description"`
	AgentType         string             `json:"agent_type"`
	Goal              string             `json:"goal"`
	Config            agentConfigPayload `json:"config"`
	Cadence           string             `json:"cadence"`
	MaxSteps          int                `json:"max_steps"`
	CanProposeActions bool               `json:"can_propose_actions"`
}

func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req agentRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	if !validAgentTypes[req.AgentType] {
		writeError(w, http.StatusBadRequest, "invalid_request", "agent_type must be monitoring, briefing, or investigation")
		return
	}
	if req.Cadence == "" {
		req.Cadence = "manual"
	}
	if !validAgentCadences[req.Cadence] {
		writeError(w, http.StatusBadRequest, "invalid_request", "cadence must be manual, hourly, daily, or weekly")
		return
	}
	if req.MaxSteps <= 0 {
		req.MaxSteps = 25
	}
	if req.MaxSteps > 200 {
		writeError(w, http.StatusBadRequest, "invalid_request", "max_steps must be 200 or fewer")
		return
	}
	config, err := buildAgentConfig(req.Config)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid config")
		return
	}

	in := store.CreateAgentInput{
		OrgID: caller.Session.OrganizationID, ActorUserID: caller.User.ID,
		Name: req.Name, Description: strings.TrimSpace(req.Description), AgentType: req.AgentType,
		Goal: strings.TrimSpace(req.Goal), Config: config, Cadence: req.Cadence,
		MaxSteps: req.MaxSteps, CanProposeActions: req.CanProposeActions,
		CorrelationID: logging.CorrelationID(r.Context()),
	}
	if req.Cadence != "manual" {
		now := time.Now().UTC()
		in.NextRunAt = &now
	}
	agent, err := s.store.CreateAgent(r.Context(), in)
	if err != nil {
		s.internalError(w, r, "create agent", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"agent": agent})
}

type updateAgentRequest struct {
	Name              *string             `json:"name"`
	Description       *string             `json:"description"`
	Goal              *string             `json:"goal"`
	Config            *agentConfigPayload `json:"config"`
	Cadence           *string             `json:"cadence"`
	MaxSteps          *int                `json:"max_steps"`
	CanProposeActions *bool               `json:"can_propose_actions"`
	Enabled           *bool               `json:"enabled"`
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req updateAgentRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	in := store.UpdateAgentInput{
		OrgID: caller.Session.OrganizationID, ActorUserID: caller.User.ID,
		AgentID: r.PathValue("id"), Name: req.Name, Description: req.Description, Goal: req.Goal,
		CanProposeActions: req.CanProposeActions, Enabled: req.Enabled,
		CorrelationID: logging.CorrelationID(r.Context()),
	}
	if req.Config != nil {
		config, err := buildAgentConfig(*req.Config)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "invalid config")
			return
		}
		in.Config = config
	}
	if req.Cadence != nil {
		if !validAgentCadences[*req.Cadence] {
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
	if req.MaxSteps != nil {
		if *req.MaxSteps <= 0 || *req.MaxSteps > 200 {
			writeError(w, http.StatusBadRequest, "invalid_request", "max_steps must be between 1 and 200")
			return
		}
		in.MaxSteps = req.MaxSteps
	}
	agent, err := s.store.UpdateAgent(r.Context(), in)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no agent with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "update agent", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent": agent})
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	err := s.store.DeleteAgent(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no agent with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "delete agent", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// handleRunAgent executes an agent now and returns the completed run.
func (s *Server) handleRunAgent(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	run, err := s.runAgent(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), "manual", logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no agent with that id")
		return
	}
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "error", "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "completed", "run": run})
}

func (s *Server) handleListAgentRuns(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	runs, err := s.store.ListAgentRuns(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		strings.TrimSpace(r.URL.Query().Get("agent_id")), parseLimit(r, 50))
	if err != nil {
		s.internalError(w, r, "list agent runs", err)
		return
	}
	if runs == nil {
		runs = []store.AgentRun{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

// handleGetAgentRun returns a run with its full activity log.
func (s *Server) handleGetAgentRun(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	run, steps, err := s.store.AgentRunByID(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no agent run with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "get agent run", err)
		return
	}
	if steps == nil {
		steps = []store.AgentStep{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run, "steps": steps})
}

// --- Approvals -----------------------------------------------------------

func (s *Server) handleListApprovals(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && status != "pending" && status != "approved" && status != "rejected" && status != "executed" {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid status filter")
		return
	}
	approvals, err := s.store.ListApprovals(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		status, parseLimit(r, 100))
	if err != nil {
		s.internalError(w, r, "list approvals", err)
		return
	}
	if approvals == nil {
		approvals = []store.AgentApproval{}
	}
	pending, _ := s.store.PendingApprovalCount(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	writeJSON(w, http.StatusOK, map[string]any{"approvals": approvals, "pending": pending})
}

type approvalDecisionRequest struct {
	Decision string `json:"decision"` // approve | reject
	Note     string `json:"note"`
}

// handleDecideApproval records a human's approve/reject decision on a proposed agent
// action. This is the mandatory gate: an agent's consequential action takes effect
// only here, by a person with the approve permission (spec §3.I, §10).
func (s *Server) handleDecideApproval(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req approvalDecisionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Decision != "approve" && req.Decision != "reject" {
		writeError(w, http.StatusBadRequest, "invalid_request", "decision must be approve or reject")
		return
	}
	ap, err := s.store.DecideApproval(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), req.Decision, strings.TrimSpace(req.Note), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no pending approval with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "decide approval", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approval": ap})
}

// --- Templates -----------------------------------------------------------

type agentTemplate struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Description       string `json:"description"`
	AgentType         string `json:"agent_type"`
	Goal              string `json:"goal"`
	Cadence           string `json:"cadence"`
	CanProposeActions bool   `json:"can_propose_actions"`
}

func (s *Server) handleAgentTemplates(w http.ResponseWriter, _ *http.Request) {
	templates := []agentTemplate{
		{
			ID: "kpi-monitor", Name: "KPI Monitor", AgentType: "monitoring", Cadence: "daily",
			Goal:        "Watch the published KPIs against their governed targets and open signals, and flag anything that needs attention.",
			Description: "Checks each in-scope KPI daily against its target and open insights; proposes a notification when something is off.",
			CanProposeActions: true,
		},
		{
			ID: "exec-briefing", Name: "Executive Briefing", AgentType: "briefing", Cadence: "weekly",
			Goal:        "Compile a weekly plain-language briefing of the headline KPIs for leadership.",
			Description: "Resolves the scoped KPIs into a briefing each week and proposes sending it to recipients.",
			CanProposeActions: true,
		},
		{
			ID: "anomaly-investigator", Name: "Anomaly Investigator", AgentType: "investigation", Cadence: "manual",
			Goal:        "Investigate a focus metric: gather its recent trend and correlated movements as hypotheses to review.",
			Description: "Runs statistical detection over a focus metric and its peers; every finding is a hypothesis, never a cause.",
			CanProposeActions: false,
		},
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": templates})
}
