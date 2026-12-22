package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/id"
)

// Phase 13: Controlled Business Actions (docs/implementation_plan.md Phase 13;
// spec §3.J, §4, §10).
//
// An action request is an approval-gated, previewable, reversible-where-supported
// operation: create a follow-up task, draft an email/notification, push a summary
// or metric to a connected tool, or trigger a workflow's action. The store owns
// persistence and the status lifecycle; the server computes previews, executes
// approved actions, and rolls them back. Tasks are the one effect with a real
// in-system result — creating one inserts a tasks row; rolling back cancels it.
//
// The action_requests / workflows / tasks SELECT+UPDATE policies admit the
// background scheduler so due workflows can be swept across tenants and then
// evaluated inside each org's scope.

// --- Domain types -------------------------------------------------------

// ActionDestination is a configured "connected tool" an outward action targets.
type ActionDestination struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Kind          string          `json:"kind"` // email|slack|webhook|task
	Config        json.RawMessage `json:"config,omitempty"`
	Enabled       bool            `json:"enabled"`
	CreatedByName string          `json:"created_by_name,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

// Task is an internal follow-up item (the reversible effect of a create_task).
type Task struct {
	ID            string     `json:"id"`
	Title         string     `json:"title"`
	Detail        string     `json:"detail"`
	Status        string     `json:"status"`   // open|done|cancelled
	Priority      string     `json:"priority"` // low|normal|high
	SourceType    string     `json:"source_type"`
	SourceRef     string     `json:"source_ref,omitempty"`
	DueDate       *time.Time `json:"due_date,omitempty"`
	AssigneeName  string     `json:"assignee_name,omitempty"`
	CreatedByName string     `json:"created_by_name,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	CompletedAt   *time.Time `json:"completed_at,omitempty"`
}

// ActionRequest is an approval-gated controlled action.
type ActionRequest struct {
	ID               string          `json:"id"`
	ActionType       string          `json:"action_type"`
	Title            string          `json:"title"`
	Detail           string          `json:"detail"`
	DestinationID    string          `json:"destination_id,omitempty"`
	DestinationName  string          `json:"destination_name,omitempty"`
	DestinationKind  string          `json:"destination_kind,omitempty"`
	Payload          json.RawMessage `json:"payload,omitempty"`
	Preview          json.RawMessage `json:"preview,omitempty"`
	Status           string          `json:"status"`
	RequiresApproval bool            `json:"requires_approval"`
	SourceType       string          `json:"source_type"`
	SourceRef        string          `json:"source_ref,omitempty"`
	Result           json.RawMessage `json:"result,omitempty"`
	RollbackRef      string          `json:"rollback_ref,omitempty"`
	WorkflowID       string          `json:"workflow_id,omitempty"`
	CreatedByName    string          `json:"created_by_name,omitempty"`
	DecidedByName    string          `json:"decided_by_name,omitempty"`
	DecidedAt        *time.Time      `json:"decided_at,omitempty"`
	ExecutedAt       *time.Time      `json:"executed_at,omitempty"`
	Note             string          `json:"note,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

// Workflow fires a pending action request when a business condition holds.
type Workflow struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	TriggerType     string          `json:"trigger_type"` // metric_threshold|insight
	MetricID        string          `json:"metric_id,omitempty"`
	MetricKey       string          `json:"metric_key,omitempty"`
	MetricName      string          `json:"metric_name,omitempty"`
	Comparison      string          `json:"comparison"`
	Threshold       float64         `json:"threshold"`
	MinSeverity     string          `json:"min_severity"`
	ActionType      string          `json:"action_type"`
	DestinationID   string          `json:"destination_id,omitempty"`
	ActionPayload   json.RawMessage `json:"action_payload,omitempty"`
	Cadence         string          `json:"cadence"`
	Enabled         bool            `json:"enabled"`
	LastTriggeredAt *time.Time      `json:"last_triggered_at,omitempty"`
	LastEvaluatedAt *time.Time      `json:"last_evaluated_at,omitempty"`
	NextRunAt       *time.Time      `json:"next_run_at,omitempty"`
	CreatedByName   string          `json:"created_by_name,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

// DueWorkflow is the minimal shape the cross-tenant scheduler needs.
type DueWorkflow struct {
	ID          string
	OrgID       string
	ActorUserID string
	Cadence     string
}

// --- Destinations --------------------------------------------------------

// CreateDestinationInput creates a connected-tool destination.
type CreateDestinationInput struct {
	OrgID, ActorUserID, Name, Kind string
	Config                         []byte
	CorrelationID                  string
}

func (s *Store) CreateDestination(ctx context.Context, in CreateDestinationInput) (ActionDestination, error) {
	destID := id.NewUUID()
	cfg := in.Config
	if len(cfg) == 0 {
		cfg = []byte("{}")
	}
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO action_destinations (id, organization_id, name, kind, config, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5::jsonb, $6::uuid)`,
			destID, in.OrgID, in.Name, in.Kind, string(cfg), in.ActorUserID); err != nil {
			if isUniqueViolation(err) {
				return ErrConflict
			}
			return fmt.Errorf("store: create destination: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "action_destination.created",
			ResourceType: "action_destination", ResourceID: destID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"name": in.Name, "kind": in.Kind},
		})
	})
	if err != nil {
		return ActionDestination{}, err
	}
	return s.destinationByID(ctx, in.OrgID, in.ActorUserID, destID)
}

const destinationSelect = `
	SELECT d.id::text, d.name, d.kind, d.config, d.enabled,
	       coalesce(u.name, u.email, ''), d.created_at, d.updated_at
	FROM action_destinations d
	LEFT JOIN users u ON u.id = d.created_by`

func scanDestination(row pgx.Row) (ActionDestination, error) {
	var d ActionDestination
	err := row.Scan(&d.ID, &d.Name, &d.Kind, &d.Config, &d.Enabled,
		&d.CreatedByName, &d.CreatedAt, &d.UpdatedAt)
	return d, err
}

func (s *Store) destinationByID(ctx context.Context, orgID, actorUserID, destID string) (ActionDestination, error) {
	var d ActionDestination
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		d, err = scanDestination(tx.QueryRow(ctx, destinationSelect+` WHERE d.id = $1::uuid`, destID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return d, err
}

func (s *Store) ListDestinations(ctx context.Context, orgID, actorUserID string) ([]ActionDestination, error) {
	var out []ActionDestination
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, destinationSelect+` ORDER BY d.created_at DESC`)
		if err != nil {
			return fmt.Errorf("store: list destinations: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			d, err := scanDestination(rows)
			if err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) DeleteDestination(ctx context.Context, orgID, actorUserID, destID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM action_destinations WHERE id = $1::uuid`, destID)
		if err != nil {
			return fmt.Errorf("store: delete destination: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "action_destination.deleted",
			ResourceType: "action_destination", ResourceID: destID, CorrelationID: correlationID,
		})
	})
}

// --- Tasks ---------------------------------------------------------------

// CreateTaskInput creates a follow-up task. Called by action execution and the
// direct task endpoint.
type CreateTaskInput struct {
	OrgID, ActorUserID    string
	Title, Detail         string
	Priority              string
	SourceType, SourceRef string
	DueDate               *time.Time
	CorrelationID         string
}

func (s *Store) CreateTask(ctx context.Context, in CreateTaskInput) (Task, error) {
	taskID := id.NewUUID()
	if in.Priority == "" {
		in.Priority = "normal"
	}
	if in.SourceType == "" {
		in.SourceType = "manual"
	}
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO tasks (id, organization_id, title, detail, priority, source_type, source_ref, due_date, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9::uuid)`,
			taskID, in.OrgID, in.Title, in.Detail, in.Priority, in.SourceType, in.SourceRef,
			in.DueDate, in.ActorUserID); err != nil {
			return fmt.Errorf("store: create task: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "task.created",
			ResourceType: "task", ResourceID: taskID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"title": in.Title, "source": in.SourceType},
		})
	})
	if err != nil {
		return Task{}, err
	}
	return s.taskByID(ctx, in.OrgID, in.ActorUserID, taskID)
}

const taskSelect = `
	SELECT t.id::text, t.title, t.detail, t.status, t.priority, t.source_type, t.source_ref,
	       t.due_date, coalesce(au.name, au.email, ''), coalesce(cu.name, cu.email, ''),
	       t.created_at, t.updated_at, t.completed_at
	FROM tasks t
	LEFT JOIN users au ON au.id = t.assignee_user_id
	LEFT JOIN users cu ON cu.id = t.created_by`

func scanTask(row pgx.Row) (Task, error) {
	var t Task
	err := row.Scan(&t.ID, &t.Title, &t.Detail, &t.Status, &t.Priority, &t.SourceType, &t.SourceRef,
		&t.DueDate, &t.AssigneeName, &t.CreatedByName, &t.CreatedAt, &t.UpdatedAt, &t.CompletedAt)
	return t, err
}

func (s *Store) taskByID(ctx context.Context, orgID, actorUserID, taskID string) (Task, error) {
	var t Task
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		t, err = scanTask(tx.QueryRow(ctx, taskSelect+` WHERE t.id = $1::uuid`, taskID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return t, err
}

// ListTasks returns tasks, optionally filtered by status ("" => all).
func (s *Store) ListTasks(ctx context.Context, orgID, actorUserID, status string, limit int) ([]Task, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var out []Task
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		q := taskSelect
		args := []any{limit}
		if status != "" {
			q += ` WHERE t.status = $2`
			args = append(args, status)
		}
		q += ` ORDER BY t.created_at DESC LIMIT $1`
		rows, err := tx.Query(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: list tasks: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			t, err := scanTask(rows)
			if err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	return out, err
}

// SetTaskStatus moves a task to a new status (open|done|cancelled), stamping
// completed_at when done. Used by the task endpoint and by action rollback.
func (s *Store) SetTaskStatus(ctx context.Context, orgID, actorUserID, taskID, status, correlationID string) (Task, error) {
	var t Task
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE tasks
			 SET status = $2, updated_at = now(),
			     completed_at = CASE WHEN $2 = 'done' THEN now() ELSE NULL END
			 WHERE id = $1::uuid`, taskID, status)
		if err != nil {
			return fmt.Errorf("store: set task status: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		t, err = scanTask(tx.QueryRow(ctx, taskSelect+` WHERE t.id = $1::uuid`, taskID))
		if err != nil {
			return err
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "task." + status,
			ResourceType: "task", ResourceID: taskID, CorrelationID: correlationID,
		})
	})
	return t, err
}

// --- Action requests -----------------------------------------------------

// CreateActionInput records a new action request (usually 'pending').
type CreateActionInput struct {
	OrgID, ActorUserID    string
	ActionType            string
	Title, Detail         string
	DestinationID         string
	Payload               []byte
	Preview               []byte
	RequiresApproval      bool
	SourceType, SourceRef string
	WorkflowID            string
	Status                string
	CorrelationID         string
}

func (s *Store) CreateAction(ctx context.Context, in CreateActionInput) (ActionRequest, error) {
	actionID := id.NewUUID()
	if in.Status == "" {
		in.Status = "pending"
	}
	payload, preview := in.Payload, in.Preview
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	if len(preview) == 0 {
		preview = []byte("{}")
	}
	if in.SourceType == "" {
		in.SourceType = "manual"
	}
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`INSERT INTO action_requests
			   (id, organization_id, action_type, title, detail, destination_id, payload, preview,
			    status, requires_approval, source_type, source_ref, workflow_id, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7::jsonb, $8::jsonb, $9, $10, $11, $12, $13, $14::uuid)`,
			actionID, in.OrgID, in.ActionType, in.Title, in.Detail, nullableUUID(in.DestinationID),
			string(payload), string(preview), in.Status, in.RequiresApproval, in.SourceType, in.SourceRef,
			nullableUUID(in.WorkflowID), in.ActorUserID)
		if err != nil {
			if isUniqueViolation(err) {
				return ErrConflict // workflow already fired this period
			}
			return fmt.Errorf("store: create action: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "action.created",
			ResourceType: "action_request", ResourceID: actionID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"action_type": in.ActionType, "status": in.Status, "workflow": in.WorkflowID},
		})
	})
	if err != nil {
		return ActionRequest{}, err
	}
	return s.ActionByID(ctx, in.OrgID, in.ActorUserID, actionID)
}

const actionSelect = `
	SELECT a.id::text, a.action_type, a.title, a.detail, coalesce(a.destination_id::text,''),
	       coalesce(d.name,''), coalesce(d.kind,''), a.payload, a.preview, a.status, a.requires_approval,
	       a.source_type, a.source_ref, a.result, a.rollback_ref, coalesce(a.workflow_id::text,''),
	       coalesce(cu.name, cu.email, ''), coalesce(du.name, du.email, ''),
	       a.decided_at, a.executed_at, a.note, a.created_at, a.updated_at
	FROM action_requests a
	LEFT JOIN action_destinations d ON d.id = a.destination_id
	LEFT JOIN users cu ON cu.id = a.created_by
	LEFT JOIN users du ON du.id = a.decided_by`

func scanAction(row pgx.Row) (ActionRequest, error) {
	var a ActionRequest
	err := row.Scan(&a.ID, &a.ActionType, &a.Title, &a.Detail, &a.DestinationID, &a.DestinationName,
		&a.DestinationKind, &a.Payload, &a.Preview, &a.Status, &a.RequiresApproval, &a.SourceType,
		&a.SourceRef, &a.Result, &a.RollbackRef, &a.WorkflowID, &a.CreatedByName, &a.DecidedByName,
		&a.DecidedAt, &a.ExecutedAt, &a.Note, &a.CreatedAt, &a.UpdatedAt)
	return a, err
}

func (s *Store) ActionByID(ctx context.Context, orgID, actorUserID, actionID string) (ActionRequest, error) {
	var a ActionRequest
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		a, err = scanAction(tx.QueryRow(ctx, actionSelect+` WHERE a.id = $1::uuid`, actionID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return a, err
}

// ListActions returns action requests, optionally filtered by status.
func (s *Store) ListActions(ctx context.Context, orgID, actorUserID, status string, limit int) ([]ActionRequest, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var out []ActionRequest
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		q := actionSelect
		args := []any{limit}
		if status != "" {
			q += ` WHERE a.status = $2`
			args = append(args, status)
		}
		q += ` ORDER BY a.created_at DESC LIMIT $1`
		rows, err := tx.Query(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: list actions: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			a, err := scanAction(rows)
			if err != nil {
				return err
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

// PendingActionCount is the sidebar badge: actions awaiting a human decision.
func (s *Store) PendingActionCount(ctx context.Context, orgID, actorUserID string) (int, error) {
	var n int
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT count(*) FROM action_requests WHERE status = 'pending'`).Scan(&n)
	})
	return n, err
}

// DecideAction records approve/reject on a pending action. Approve transitions to
// 'approved' (the server then executes it); reject transitions to 'rejected'. The
// decision is the mandatory human gate (spec §3.J, §10).
func (s *Store) DecideAction(ctx context.Context, orgID, actorUserID, actionID, newStatus, note, correlationID string) (ActionRequest, error) {
	var a ActionRequest
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE action_requests
			 SET status = $2, decided_by = $3::uuid, decided_at = now(), note = $4, updated_at = now()
			 WHERE id = $1::uuid AND status IN ('pending','draft')`,
			actionID, newStatus, actorUserID, note)
		if err != nil {
			return fmt.Errorf("store: decide action: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		a, err = scanAction(tx.QueryRow(ctx, actionSelect+` WHERE a.id = $1::uuid`, actionID))
		if err != nil {
			return err
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "action." + newStatus,
			ResourceType: "action_request", ResourceID: actionID, CorrelationID: correlationID,
			Metadata: map[string]any{"action_type": a.ActionType},
		})
	})
	return a, err
}

// RecordActionResult writes the execution outcome and final status (executed |
// failed | rolled_back), with the rollback reference where the effect is
// reversible. Audited as the privileged, consequential step it is (spec §4, §9).
func (s *Store) RecordActionResult(ctx context.Context, orgID, actorUserID, actionID, status string, result []byte, rollbackRef, correlationID string) (ActionRequest, error) {
	var a ActionRequest
	if len(result) == 0 {
		result = []byte("{}")
	}
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE action_requests
			 SET status = $2, result = $3::jsonb, rollback_ref = $4, updated_at = now(),
			     executed_at = CASE WHEN $2 = 'executed' THEN now() ELSE executed_at END
			 WHERE id = $1::uuid`,
			actionID, status, string(result), rollbackRef)
		if err != nil {
			return fmt.Errorf("store: record action result: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		a, err = scanAction(tx.QueryRow(ctx, actionSelect+` WHERE a.id = $1::uuid`, actionID))
		if err != nil {
			return err
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "action." + status,
			ResourceType: "action_request", ResourceID: actionID, CorrelationID: correlationID,
			Metadata: map[string]any{"action_type": a.ActionType, "rollback_ref": rollbackRef},
		})
	})
	return a, err
}

// --- Workflows -----------------------------------------------------------

// CreateWorkflowInput creates a workflow rule.
type CreateWorkflowInput struct {
	OrgID, ActorUserID string
	Name, Description  string
	TriggerType        string
	MetricID           string
	Comparison         string
	Threshold          float64
	MinSeverity        string
	ActionType         string
	DestinationID      string
	ActionPayload      []byte
	Cadence            string
	NextRunAt          *time.Time
	CorrelationID      string
}

func (s *Store) CreateWorkflow(ctx context.Context, in CreateWorkflowInput) (Workflow, error) {
	wfID := id.NewUUID()
	payload := in.ActionPayload
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	if in.TriggerType == "" {
		in.TriggerType = "metric_threshold"
	}
	if in.Comparison == "" {
		in.Comparison = "gte"
	}
	if in.MinSeverity == "" {
		in.MinSeverity = "warning"
	}
	if in.Cadence == "" {
		in.Cadence = "daily"
	}
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO workflows
			   (id, organization_id, name, description, trigger_type, metric_id, comparison, threshold,
			    min_severity, action_type, destination_id, action_payload, cadence, next_run_at, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb, $13, $14, $15::uuid)`,
			wfID, in.OrgID, in.Name, in.Description, in.TriggerType, nullableUUID(in.MetricID), in.Comparison,
			in.Threshold, in.MinSeverity, in.ActionType, nullableUUID(in.DestinationID), string(payload),
			in.Cadence, in.NextRunAt, in.ActorUserID); err != nil {
			return fmt.Errorf("store: create workflow: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "workflow.created",
			ResourceType: "workflow", ResourceID: wfID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"name": in.Name, "trigger": in.TriggerType},
		})
	})
	if err != nil {
		return Workflow{}, err
	}
	return s.WorkflowByID(ctx, in.OrgID, in.ActorUserID, wfID)
}

const workflowSelect = `
	SELECT w.id::text, w.name, w.description, w.trigger_type, coalesce(w.metric_id::text,''),
	       coalesce(m.metric_key,''), coalesce(m.display_name,''), w.comparison, w.threshold,
	       w.min_severity, w.action_type, coalesce(w.destination_id::text,''), w.action_payload,
	       w.cadence, w.enabled, w.last_triggered_at, w.last_evaluated_at, w.next_run_at,
	       coalesce(u.name, u.email, ''), w.created_at, w.updated_at
	FROM workflows w
	LEFT JOIN metrics m ON m.id = w.metric_id
	LEFT JOIN users u ON u.id = w.created_by`

func scanWorkflow(row pgx.Row) (Workflow, error) {
	var w Workflow
	err := row.Scan(&w.ID, &w.Name, &w.Description, &w.TriggerType, &w.MetricID, &w.MetricKey, &w.MetricName,
		&w.Comparison, &w.Threshold, &w.MinSeverity, &w.ActionType, &w.DestinationID, &w.ActionPayload,
		&w.Cadence, &w.Enabled, &w.LastTriggeredAt, &w.LastEvaluatedAt, &w.NextRunAt, &w.CreatedByName,
		&w.CreatedAt, &w.UpdatedAt)
	return w, err
}

func (s *Store) WorkflowByID(ctx context.Context, orgID, actorUserID, wfID string) (Workflow, error) {
	var w Workflow
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		w, err = scanWorkflow(tx.QueryRow(ctx, workflowSelect+` WHERE w.id = $1::uuid`, wfID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return w, err
}

func (s *Store) ListWorkflows(ctx context.Context, orgID, actorUserID string) ([]Workflow, error) {
	var out []Workflow
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, workflowSelect+` ORDER BY w.updated_at DESC`)
		if err != nil {
			return fmt.Errorf("store: list workflows: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			w, err := scanWorkflow(rows)
			if err != nil {
				return err
			}
			out = append(out, w)
		}
		return rows.Err()
	})
	return out, err
}

// UpdateWorkflowInput edits a workflow. Nil fields are left unchanged.
type UpdateWorkflowInput struct {
	OrgID, ActorUserID string
	WorkflowID         string
	Name, Description  *string
	Comparison         *string
	Threshold          *float64
	MinSeverity        *string
	ActionType         *string
	DestinationID      *string
	ActionPayload      []byte
	Cadence            *string
	Enabled            *bool
	NextRunAt          *time.Time
	ClearNextRun       bool
	CorrelationID      string
}

func (s *Store) UpdateWorkflow(ctx context.Context, in UpdateWorkflowInput) (Workflow, error) {
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		sets := []string{"updated_at = now()"}
		args := []any{in.WorkflowID}
		add := func(expr string, val any) {
			args = append(args, val)
			sets = append(sets, fmt.Sprintf("%s = $%d", expr, len(args)))
		}
		if in.Name != nil {
			add("name", *in.Name)
		}
		if in.Description != nil {
			add("description", *in.Description)
		}
		if in.Comparison != nil {
			add("comparison", *in.Comparison)
		}
		if in.Threshold != nil {
			add("threshold", *in.Threshold)
		}
		if in.MinSeverity != nil {
			add("min_severity", *in.MinSeverity)
		}
		if in.ActionType != nil {
			add("action_type", *in.ActionType)
		}
		if in.DestinationID != nil {
			args = append(args, nullableUUID(*in.DestinationID))
			sets = append(sets, fmt.Sprintf("destination_id = $%d", len(args)))
		}
		if in.ActionPayload != nil {
			args = append(args, string(in.ActionPayload))
			sets = append(sets, fmt.Sprintf("action_payload = $%d::jsonb", len(args)))
		}
		if in.Cadence != nil {
			add("cadence", *in.Cadence)
		}
		if in.Enabled != nil {
			add("enabled", *in.Enabled)
		}
		if in.ClearNextRun {
			sets = append(sets, "next_run_at = NULL")
		} else if in.NextRunAt != nil {
			add("next_run_at", *in.NextRunAt)
		}
		q := fmt.Sprintf(`UPDATE workflows SET %s WHERE id = $1::uuid`, strings.Join(sets, ", "))
		tag, err := tx.Exec(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: update workflow: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "workflow.updated",
			ResourceType: "workflow", ResourceID: in.WorkflowID, CorrelationID: in.CorrelationID,
		})
	})
	if err != nil {
		return Workflow{}, err
	}
	return s.WorkflowByID(ctx, in.OrgID, in.ActorUserID, in.WorkflowID)
}

func (s *Store) DeleteWorkflow(ctx context.Context, orgID, actorUserID, wfID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM workflows WHERE id = $1::uuid`, wfID)
		if err != nil {
			return fmt.Errorf("store: delete workflow: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "workflow.deleted",
			ResourceType: "workflow", ResourceID: wfID, CorrelationID: correlationID,
		})
	})
}

// MarkWorkflowEvaluated advances a workflow's bookkeeping after a sweep.
func (s *Store) MarkWorkflowEvaluated(ctx context.Context, orgID, actorUserID, wfID string, triggered bool, nextRunAt *time.Time) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`UPDATE workflows
			 SET last_evaluated_at = now(), next_run_at = $2,
			     last_triggered_at = CASE WHEN $3 THEN now() ELSE last_triggered_at END,
			     updated_at = now()
			 WHERE id = $1::uuid`, wfID, nextRunAt, triggered)
		if err != nil {
			return fmt.Errorf("store: mark workflow evaluated: %w", err)
		}
		return nil
	})
}

// DueWorkflows reads enabled workflows whose next run is due, across all tenants
// (bypass-scoped), each paired with its creator to act as.
func (s *Store) DueWorkflows(ctx context.Context, limit int) ([]DueWorkflow, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var out []DueWorkflow
	err := s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT id::text, organization_id::text, coalesce(created_by::text,''), cadence
			 FROM workflows
			 WHERE enabled AND next_run_at IS NOT NULL AND next_run_at <= now()
			 ORDER BY next_run_at LIMIT $1`, limit)
		if err != nil {
			return fmt.Errorf("store: due workflows: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var d DueWorkflow
			if err := rows.Scan(&d.ID, &d.OrgID, &d.ActorUserID, &d.Cadence); err != nil {
				return err
			}
			if d.ActorUserID != "" {
				out = append(out, d)
			}
		}
		return rows.Err()
	})
	return out, err
}
