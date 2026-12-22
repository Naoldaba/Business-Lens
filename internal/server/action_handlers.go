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

// Phase 13: Controlled Business Actions handlers (docs/implementation_plan.md
// Phase 13; spec §3.J, §4, §10).
//
// Surfaces: action destinations (connected tools), the approval-gated action
// requests (create → preview → approve/reject → execute → rollback), internal
// follow-up tasks, and workflow rules that queue pending actions when a business
// condition is met. Nothing consequential ever happens without an explicit human
// decision, and every step is audited.

var validDestinationKinds = map[string]bool{
	"email": true, "slack": true, "webhook": true, "task": true,
}
var validWorkflowTriggers = map[string]bool{"metric_threshold": true, "insight": true}
var validTaskStatuses = map[string]bool{"open": true, "done": true, "cancelled": true}

// validComparisons, validSeverities, and validCadences are shared with the alert
// handlers (alert_handlers.go) — same package.

// --- Destinations --------------------------------------------------------

func (s *Server) handleListDestinations(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	dests, err := s.store.ListDestinations(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list destinations", err)
		return
	}
	if dests == nil {
		dests = []store.ActionDestination{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"destinations": dests})
}

type destinationRequest struct {
	Name   string          `json:"name"`
	Kind   string          `json:"kind"`
	Config json.RawMessage `json:"config"`
}

func (s *Server) handleCreateDestination(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req destinationRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	if !validDestinationKinds[req.Kind] {
		writeError(w, http.StatusBadRequest, "invalid_request", "kind must be email, slack, webhook, or task")
		return
	}
	dest, err := s.store.CreateDestination(r.Context(), store.CreateDestinationInput{
		OrgID: caller.Session.OrganizationID, ActorUserID: caller.User.ID,
		Name: req.Name, Kind: req.Kind, Config: req.Config,
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", "a destination with that name already exists")
		return
	}
	if err != nil {
		s.internalError(w, r, "create destination", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"destination": dest})
}

func (s *Server) handleDeleteDestination(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	err := s.store.DeleteDestination(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no destination with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "delete destination", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- Action requests -----------------------------------------------------

func (s *Server) handleListActions(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	actions, err := s.store.ListActions(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		status, parseLimit(r, 100))
	if err != nil {
		s.internalError(w, r, "list actions", err)
		return
	}
	if actions == nil {
		actions = []store.ActionRequest{}
	}
	pending, _ := s.store.PendingActionCount(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	writeJSON(w, http.StatusOK, map[string]any{"actions": actions, "pending": pending})
}

type actionRequestBody struct {
	ActionType    string        `json:"action_type"`
	Title         string        `json:"title"`
	Detail        string        `json:"detail"`
	DestinationID string        `json:"destination_id"`
	Payload       actionPayload `json:"payload"`
	SourceType    string        `json:"source_type"`
	SourceRef     string        `json:"source_ref"`
	// preview: when true, compute and return the dry-run preview without storing.
	Preview bool `json:"preview"`
}

// handleCreateAction composes a controlled action: it always computes a dry-run
// preview (spec §3.J). With preview=true it returns that preview without storing;
// otherwise it stores the request as 'pending', awaiting human approval.
func (s *Server) handleCreateAction(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID
	var req actionRequestBody
	if !decodeJSON(w, r, &req) {
		return
	}
	if !validActionTypes[req.ActionType] || req.ActionType == "trigger_workflow" {
		writeError(w, http.StatusBadRequest, "invalid_request", "unsupported action_type")
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	if req.Title == "" {
		req.Title = actionTypeLabel(req.ActionType)
	}

	// Load the destination (for outward actions) so the preview is accurate.
	var dest *store.ActionDestination
	if req.DestinationID != "" {
		dests, _ := s.store.ListDestinations(r.Context(), orgID, userID)
		for i := range dests {
			if dests[i].ID == req.DestinationID {
				dest = &dests[i]
			}
		}
		if dest == nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "no destination with that id")
			return
		}
	}
	if req.ActionType != "create_task" && dest == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "this action requires a destination")
		return
	}

	preview := s.buildActionPreview(r.Context(), orgID, userID, req.ActionType, req.Payload, dest)

	if req.Preview {
		writeJSON(w, http.StatusOK, map[string]any{"preview": preview})
		return
	}

	payloadBytes, _ := json.Marshal(req.Payload)
	action, err := s.store.CreateAction(r.Context(), store.CreateActionInput{
		OrgID: orgID, ActorUserID: userID, ActionType: req.ActionType, Title: req.Title,
		Detail: strings.TrimSpace(req.Detail), DestinationID: req.DestinationID, Payload: payloadBytes,
		Preview: mustJSON(preview), RequiresApproval: true, SourceType: strings.TrimSpace(req.SourceType),
		SourceRef: strings.TrimSpace(req.SourceRef), Status: "pending",
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if err != nil {
		s.internalError(w, r, "create action", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"action": action})
}

type actionDecisionRequest struct {
	Decision string `json:"decision"` // approve | reject
	Note     string `json:"note"`
}

// handleDecideAction is the mandatory human gate. Approving a request also
// executes it (and records the outcome + rollback reference); rejecting closes
// it (spec §3.J, §10).
func (s *Server) handleDecideAction(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID
	corr := logging.CorrelationID(r.Context())
	var req actionDecisionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Decision != "approve" && req.Decision != "reject" {
		writeError(w, http.StatusBadRequest, "invalid_request", "decision must be approve or reject")
		return
	}

	newStatus := "rejected"
	if req.Decision == "approve" {
		newStatus = "approved"
	}
	action, err := s.store.DecideAction(r.Context(), orgID, userID, r.PathValue("id"),
		newStatus, strings.TrimSpace(req.Note), corr)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no pending action with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "decide action", err)
		return
	}

	if req.Decision == "reject" {
		writeJSON(w, http.StatusOK, map[string]any{"action": action})
		return
	}

	// Approved → execute now and record the outcome (executed | failed).
	status, result, rollbackRef := s.executeAction(r.Context(), orgID, userID, action, corr)
	final, err := s.store.RecordActionResult(r.Context(), orgID, userID, action.ID, status, result, rollbackRef, corr)
	if err != nil {
		s.internalError(w, r, "record action result", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"action": final})
}

// handleRollbackAction undoes an executed, reversible action (currently a
// created task → cancelled). Not-reversible actions are refused with a clear
// reason (spec §3.J: rollback where supported).
func (s *Server) handleRollbackAction(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID
	corr := logging.CorrelationID(r.Context())

	action, err := s.store.ActionByID(r.Context(), orgID, userID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no action with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "load action", err)
		return
	}
	if action.Status != "executed" {
		writeError(w, http.StatusBadRequest, "invalid_request", "only an executed action can be rolled back")
		return
	}
	if !isReversible(action.ActionType) || action.RollbackRef == "" {
		writeError(w, http.StatusBadRequest, "not_reversible",
			"this action type cannot be rolled back (delivery is not reversible)")
		return
	}

	if _, err := s.store.SetTaskStatus(r.Context(), orgID, userID, action.RollbackRef, "cancelled", corr); err != nil &&
		!errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, "cancel task", err)
		return
	}
	result := mustJSON(map[string]any{"ok": true, "message": "The created task was cancelled."})
	final, err := s.store.RecordActionResult(r.Context(), orgID, userID, action.ID, "rolled_back", result, action.RollbackRef, corr)
	if err != nil {
		s.internalError(w, r, "record rollback", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"action": final})
}

// --- Tasks ---------------------------------------------------------------

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	tasks, err := s.store.ListTasks(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		status, parseLimit(r, 200))
	if err != nil {
		s.internalError(w, r, "list tasks", err)
		return
	}
	if tasks == nil {
		tasks = []store.Task{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

type taskRequest struct {
	Title      string `json:"title"`
	Detail     string `json:"detail"`
	Priority   string `json:"priority"`
	SourceType string `json:"source_type"`
	SourceRef  string `json:"source_ref"`
}

// handleCreateTask creates a follow-up task directly (e.g. from an insight). This
// is an internal, reversible record — not an outward action — so it does not need
// the approval gate; it is still audited.
func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req taskRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	if req.Title == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "title is required")
		return
	}
	if req.Priority != "" && req.Priority != "low" && req.Priority != "normal" && req.Priority != "high" {
		writeError(w, http.StatusBadRequest, "invalid_request", "priority must be low, normal, or high")
		return
	}
	task, err := s.store.CreateTask(r.Context(), store.CreateTaskInput{
		OrgID: caller.Session.OrganizationID, ActorUserID: caller.User.ID,
		Title: req.Title, Detail: strings.TrimSpace(req.Detail), Priority: req.Priority,
		SourceType: strings.TrimSpace(req.SourceType), SourceRef: strings.TrimSpace(req.SourceRef),
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if err != nil {
		s.internalError(w, r, "create task", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"task": task})
}

type taskStatusRequest struct {
	Status string `json:"status"`
}

func (s *Server) handleSetTaskStatus(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req taskStatusRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !validTaskStatuses[req.Status] {
		writeError(w, http.StatusBadRequest, "invalid_request", "status must be open, done, or cancelled")
		return
	}
	task, err := s.store.SetTaskStatus(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), req.Status, logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no task with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "set task status", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": task})
}

// --- Workflows -----------------------------------------------------------

func (s *Server) handleListWorkflows(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	workflows, err := s.store.ListWorkflows(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list workflows", err)
		return
	}
	if workflows == nil {
		workflows = []store.Workflow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"workflows": workflows})
}

type workflowRequest struct {
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	TriggerType   string          `json:"trigger_type"`
	MetricID      string          `json:"metric_id"`
	Comparison    string          `json:"comparison"`
	Threshold     float64         `json:"threshold"`
	MinSeverity   string          `json:"min_severity"`
	ActionType    string          `json:"action_type"`
	DestinationID string          `json:"destination_id"`
	ActionPayload json.RawMessage `json:"action_payload"`
	Cadence       string          `json:"cadence"`
}

func (s *Server) handleCreateWorkflow(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req workflowRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	if req.TriggerType == "" {
		req.TriggerType = "metric_threshold"
	}
	if !validWorkflowTriggers[req.TriggerType] {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid trigger_type")
		return
	}
	if req.MetricID == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "metric_id is required")
		return
	}
	if req.Comparison == "" {
		req.Comparison = "gte"
	}
	if !validComparisons[req.Comparison] {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid comparison")
		return
	}
	if req.MinSeverity == "" {
		req.MinSeverity = "warning"
	}
	if !validSeverities[req.MinSeverity] {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid min_severity")
		return
	}
	if !validActionTypes[req.ActionType] || req.ActionType == "trigger_workflow" {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid action_type")
		return
	}
	if req.Cadence == "" {
		req.Cadence = "daily"
	}
	if !validCadences[req.Cadence] {
		writeError(w, http.StatusBadRequest, "invalid_request", "cadence must be hourly, daily, or weekly")
		return
	}
	if req.ActionType != "create_task" && req.DestinationID == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "this action requires a destination")
		return
	}
	now := time.Now().UTC()
	wf, err := s.store.CreateWorkflow(r.Context(), store.CreateWorkflowInput{
		OrgID: caller.Session.OrganizationID, ActorUserID: caller.User.ID,
		Name: req.Name, Description: strings.TrimSpace(req.Description), TriggerType: req.TriggerType,
		MetricID: req.MetricID, Comparison: req.Comparison, Threshold: req.Threshold,
		MinSeverity: req.MinSeverity, ActionType: req.ActionType, DestinationID: req.DestinationID,
		ActionPayload: req.ActionPayload, Cadence: req.Cadence, NextRunAt: &now,
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if err != nil {
		s.internalError(w, r, "create workflow", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"workflow": wf})
}

type updateWorkflowRequest struct {
	Name          *string         `json:"name"`
	Description   *string         `json:"description"`
	Comparison    *string         `json:"comparison"`
	Threshold     *float64        `json:"threshold"`
	MinSeverity   *string         `json:"min_severity"`
	ActionType    *string         `json:"action_type"`
	DestinationID *string         `json:"destination_id"`
	ActionPayload json.RawMessage `json:"action_payload"`
	Cadence       *string         `json:"cadence"`
	Enabled       *bool           `json:"enabled"`
}

func (s *Server) handleUpdateWorkflow(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req updateWorkflowRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	in := store.UpdateWorkflowInput{
		OrgID: caller.Session.OrganizationID, ActorUserID: caller.User.ID, WorkflowID: r.PathValue("id"),
		Name: req.Name, Description: req.Description, Comparison: req.Comparison, Threshold: req.Threshold,
		MinSeverity: req.MinSeverity, ActionType: req.ActionType, DestinationID: req.DestinationID,
		ActionPayload: req.ActionPayload, Enabled: req.Enabled,
		CorrelationID: logging.CorrelationID(r.Context()),
	}
	if req.Comparison != nil && !validComparisons[*req.Comparison] {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid comparison")
		return
	}
	if req.Cadence != nil {
		if !validCadences[*req.Cadence] {
			writeError(w, http.StatusBadRequest, "invalid_request", "invalid cadence")
			return
		}
		in.Cadence = req.Cadence
		now := time.Now().UTC()
		in.NextRunAt = &now
	}
	wf, err := s.store.UpdateWorkflow(r.Context(), in)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no workflow with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "update workflow", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workflow": wf})
}

func (s *Server) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	err := s.store.DeleteWorkflow(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no workflow with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "delete workflow", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// handleRunWorkflow evaluates a workflow now (on demand) and reports whether it
// fired a pending action.
func (s *Server) handleRunWorkflow(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID
	wf, err := s.store.WorkflowByID(r.Context(), orgID, userID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no workflow with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "load workflow", err)
		return
	}
	fired, err := s.evaluateWorkflow(r.Context(), orgID, userID, wf, logging.CorrelationID(r.Context()))
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"fired": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"fired": fired})
}
