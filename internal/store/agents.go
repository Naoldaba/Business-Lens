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

// Phase 12: Proactive AI Analyst & Agents (docs/implementation_plan.md Phase 12;
// spec §3.I, §10).
//
// An agent is a bounded, read-only worker that runs on a cadence (or on demand) to
// monitor KPIs, prepare briefings, or investigate anomalies. Every run logs its
// steps to agent_steps (the activity log). An agent NEVER takes a consequential
// action on its own: anything outward-facing is recorded as an agent_approval that a
// human must approve first — human-controlled autonomy (spec §3.I).
//
// The agents SELECT/UPDATE policies admit the background scheduler so due agents can
// be found across tenants and run inside each org's scope.

// --- Domain types -------------------------------------------------------

// Agent is a configured proactive worker.
type Agent struct {
	ID                string          `json:"id"`
	Name              string          `json:"name"`
	Description       string          `json:"description"`
	AgentType         string          `json:"agent_type"` // monitoring|briefing|investigation
	Goal              string          `json:"goal"`
	Config            json.RawMessage `json:"config"`
	Cadence           string          `json:"cadence"` // manual|hourly|daily|weekly
	MaxSteps          int             `json:"max_steps"`
	CanProposeActions bool            `json:"can_propose_actions"`
	Enabled           bool            `json:"enabled"`
	LastRunAt         *time.Time      `json:"last_run_at,omitempty"`
	NextRunAt         *time.Time      `json:"next_run_at,omitempty"`
	CreatedByName     string          `json:"created_by_name,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

// AgentRun is one execution of an agent.
type AgentRun struct {
	ID             string     `json:"id"`
	AgentID        string     `json:"agent_id"`
	AgentName      string     `json:"agent_name,omitempty"`
	AgentType      string     `json:"agent_type,omitempty"`
	Trigger        string     `json:"trigger"`
	Status         string     `json:"status"`
	Summary        string     `json:"summary"`
	StepsCount     int        `json:"steps_count"`
	ProposalsCount int        `json:"proposals_count"`
	StartedAt      time.Time  `json:"started_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
}

// AgentStep is one logged step of a run.
type AgentStep struct {
	ID        string          `json:"id"`
	Seq       int             `json:"seq"`
	StepType  string          `json:"step_type"`
	Title     string          `json:"title"`
	Detail    string          `json:"detail"`
	Data      json.RawMessage `json:"data,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

// AgentApproval is a consequential action an agent proposed, awaiting a human.
type AgentApproval struct {
	ID            string          `json:"id"`
	AgentID       string          `json:"agent_id"`
	AgentName     string          `json:"agent_name,omitempty"`
	RunID         string          `json:"run_id,omitempty"`
	ActionType    string          `json:"action_type"`
	Title         string          `json:"title"`
	Detail        string          `json:"detail"`
	Payload       json.RawMessage `json:"payload,omitempty"`
	Status        string          `json:"status"`
	DecidedByName string          `json:"decided_by_name,omitempty"`
	DecidedAt     *time.Time      `json:"decided_at,omitempty"`
	Note          string          `json:"note,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
}

// DueAgent is the minimal shape the cross-tenant scheduler needs.
type DueAgent struct {
	ID          string
	OrgID       string
	ActorUserID string
	Cadence     string
}

// --- CRUD ----------------------------------------------------------------

// CreateAgentInput creates an agent definition.
type CreateAgentInput struct {
	OrgID             string
	ActorUserID       string
	Name              string
	Description       string
	AgentType         string
	Goal              string
	Config            []byte
	Cadence           string
	MaxSteps          int
	CanProposeActions bool
	NextRunAt         *time.Time
	CorrelationID     string
}

func (s *Store) CreateAgent(ctx context.Context, in CreateAgentInput) (Agent, error) {
	agentID := id.NewUUID()
	if in.Cadence == "" {
		in.Cadence = "manual"
	}
	if in.MaxSteps <= 0 {
		in.MaxSteps = 25
	}
	config := in.Config
	if len(config) == 0 {
		config = []byte("{}")
	}
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO agents
			   (id, organization_id, name, description, agent_type, goal, config, cadence,
			    max_steps, can_propose_actions, enabled, next_run_at, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7::jsonb, $8, $9, $10, true, $11, $12::uuid)`,
			agentID, in.OrgID, in.Name, in.Description, in.AgentType, in.Goal, string(config),
			in.Cadence, in.MaxSteps, in.CanProposeActions, in.NextRunAt, in.ActorUserID); err != nil {
			return fmt.Errorf("store: create agent: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "agent.created",
			ResourceType: "agent", ResourceID: agentID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"name": in.Name, "type": in.AgentType, "cadence": in.Cadence},
		})
	})
	if err != nil {
		return Agent{}, err
	}
	return s.AgentByID(ctx, in.OrgID, in.ActorUserID, agentID)
}

// UpdateAgentInput edits an agent. Nil fields are left unchanged.
type UpdateAgentInput struct {
	OrgID             string
	ActorUserID       string
	AgentID           string
	Name              *string
	Description       *string
	Goal              *string
	Config            []byte
	Cadence           *string
	MaxSteps          *int
	CanProposeActions *bool
	Enabled           *bool
	NextRunAt         *time.Time
	ClearNextRun      bool
	CorrelationID     string
}

func (s *Store) UpdateAgent(ctx context.Context, in UpdateAgentInput) (Agent, error) {
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		sets := []string{"updated_at = now()"}
		args := []any{in.AgentID}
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
		if in.Goal != nil {
			add("goal", *in.Goal)
		}
		if in.Config != nil {
			args = append(args, string(in.Config))
			sets = append(sets, fmt.Sprintf("config = $%d::jsonb", len(args)))
		}
		if in.Cadence != nil {
			add("cadence", *in.Cadence)
		}
		if in.MaxSteps != nil {
			add("max_steps", *in.MaxSteps)
		}
		if in.CanProposeActions != nil {
			add("can_propose_actions", *in.CanProposeActions)
		}
		if in.Enabled != nil {
			add("enabled", *in.Enabled)
		}
		if in.ClearNextRun {
			sets = append(sets, "next_run_at = NULL")
		} else if in.NextRunAt != nil {
			add("next_run_at", *in.NextRunAt)
		}
		q := fmt.Sprintf(`UPDATE agents SET %s WHERE id = $1::uuid`, strings.Join(sets, ", "))
		tag, err := tx.Exec(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: update agent: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "agent.updated",
			ResourceType: "agent", ResourceID: in.AgentID, CorrelationID: in.CorrelationID,
		})
	})
	if err != nil {
		return Agent{}, err
	}
	return s.AgentByID(ctx, in.OrgID, in.ActorUserID, in.AgentID)
}

func (s *Store) DeleteAgent(ctx context.Context, orgID, actorUserID, agentID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM agents WHERE id = $1::uuid`, agentID)
		if err != nil {
			return fmt.Errorf("store: delete agent: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "agent.deleted",
			ResourceType: "agent", ResourceID: agentID, CorrelationID: correlationID,
		})
	})
}

const agentSelect = `
	SELECT a.id::text, a.name, a.description, a.agent_type, a.goal, a.config, a.cadence,
	       a.max_steps, a.can_propose_actions, a.enabled, a.last_run_at, a.next_run_at,
	       coalesce(u.name, u.email, ''), a.created_at, a.updated_at
	FROM agents a
	LEFT JOIN users u ON u.id = a.created_by`

func scanAgent(row pgx.Row) (Agent, error) {
	var a Agent
	err := row.Scan(&a.ID, &a.Name, &a.Description, &a.AgentType, &a.Goal, &a.Config, &a.Cadence,
		&a.MaxSteps, &a.CanProposeActions, &a.Enabled, &a.LastRunAt, &a.NextRunAt,
		&a.CreatedByName, &a.CreatedAt, &a.UpdatedAt)
	return a, err
}

func (s *Store) ListAgents(ctx context.Context, orgID, actorUserID string) ([]Agent, error) {
	var out []Agent
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, agentSelect+` ORDER BY a.updated_at DESC`)
		if err != nil {
			return fmt.Errorf("store: list agents: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			a, err := scanAgent(rows)
			if err != nil {
				return fmt.Errorf("store: scan agent: %w", err)
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) AgentByID(ctx context.Context, orgID, actorUserID, agentID string) (Agent, error) {
	var a Agent
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		a, err = scanAgent(tx.QueryRow(ctx, agentSelect+` WHERE a.id = $1::uuid`, agentID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return Agent{}, err
	}
	return a, nil
}

// --- Run lifecycle -------------------------------------------------------

// StartAgentRun opens a new run in the 'running' state and returns its id.
func (s *Store) StartAgentRun(ctx context.Context, orgID, actorUserID, agentID, trigger string) (string, error) {
	runID := id.NewUUID()
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`INSERT INTO agent_runs (id, organization_id, agent_id, trigger, status, created_by)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, 'running', $5::uuid)`,
			runID, orgID, agentID, trigger, actorUserID)
		if err != nil {
			return fmt.Errorf("store: start agent run: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return runID, nil
}

// AppendAgentStep logs one step of a run (the activity log).
func (s *Store) AppendAgentStep(ctx context.Context, orgID, actorUserID, runID string, seq int,
	stepType, title, detail string, data []byte) error {
	if len(data) == 0 {
		data = []byte("{}")
	}
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`INSERT INTO agent_steps (id, organization_id, run_id, seq, step_type, title, detail, data)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8::jsonb)`,
			id.NewUUID(), orgID, runID, seq, stepType, title, detail, string(data))
		if err != nil {
			return fmt.Errorf("store: append agent step: %w", err)
		}
		return nil
	})
}

// FinishAgentRunInput closes out a run.
type FinishAgentRunInput struct {
	OrgID          string
	ActorUserID    string
	AgentID        string
	RunID          string
	Status         string // completed | failed
	Summary        string
	StepsCount     int
	ProposalsCount int
	CorrelationID  string
}

// FinishAgentRun records the run's outcome, advances the agent's bookkeeping, and
// audits it.
func (s *Store) FinishAgentRun(ctx context.Context, in FinishAgentRunInput, nextRunAt *time.Time) error {
	return s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`UPDATE agent_runs
			 SET status = $2, summary = $3, steps_count = $4, proposals_count = $5, finished_at = now()
			 WHERE id = $1::uuid`,
			in.RunID, in.Status, in.Summary, in.StepsCount, in.ProposalsCount); err != nil {
			return fmt.Errorf("store: finish agent run: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`UPDATE agents SET last_run_at = now(), next_run_at = $2, updated_at = now()
			 WHERE id = $1::uuid`, in.AgentID, nextRunAt); err != nil {
			return fmt.Errorf("store: advance agent: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "agent.run",
			ResourceType: "agent", ResourceID: in.AgentID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{
				"run_id": in.RunID, "status": in.Status,
				"steps": in.StepsCount, "proposals": in.ProposalsCount,
			},
		})
	})
}

const agentRunSelect = `
	SELECT r.id::text, r.agent_id::text, coalesce(a.name,''), coalesce(a.agent_type,''),
	       r.trigger, r.status, r.summary, r.steps_count, r.proposals_count,
	       r.started_at, r.finished_at
	FROM agent_runs r
	LEFT JOIN agents a ON a.id = r.agent_id`

func scanAgentRun(row pgx.Row) (AgentRun, error) {
	var r AgentRun
	err := row.Scan(&r.ID, &r.AgentID, &r.AgentName, &r.AgentType, &r.Trigger, &r.Status,
		&r.Summary, &r.StepsCount, &r.ProposalsCount, &r.StartedAt, &r.FinishedAt)
	return r, err
}

// ListAgentRuns returns recent runs, optionally filtered to one agent.
func (s *Store) ListAgentRuns(ctx context.Context, orgID, actorUserID, agentID string, limit int) ([]AgentRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []AgentRun
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		q := agentRunSelect
		args := []any{limit}
		if agentID != "" {
			q += ` WHERE r.agent_id = $2::uuid`
			args = append(args, agentID)
		}
		q += ` ORDER BY r.started_at DESC LIMIT $1`
		rows, err := tx.Query(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: list agent runs: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			r, err := scanAgentRun(rows)
			if err != nil {
				return fmt.Errorf("store: scan agent run: %w", err)
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

// AgentRunByID returns a run and its ordered steps (the activity log).
func (s *Store) AgentRunByID(ctx context.Context, orgID, actorUserID, runID string) (AgentRun, []AgentStep, error) {
	var run AgentRun
	var steps []AgentStep
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		run, err = scanAgentRun(tx.QueryRow(ctx, agentRunSelect+` WHERE r.id = $1::uuid`, runID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx,
			`SELECT id::text, seq, step_type, title, detail, data, created_at
			 FROM agent_steps WHERE run_id = $1::uuid ORDER BY seq`, runID)
		if err != nil {
			return fmt.Errorf("store: list agent steps: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var st AgentStep
			if err := rows.Scan(&st.ID, &st.Seq, &st.StepType, &st.Title, &st.Detail,
				&st.Data, &st.CreatedAt); err != nil {
				return fmt.Errorf("store: scan agent step: %w", err)
			}
			steps = append(steps, st)
		}
		return rows.Err()
	})
	if err != nil {
		return AgentRun{}, nil, err
	}
	return run, steps, nil
}

// --- Approvals -----------------------------------------------------------

// CreateApprovalInput is a consequential action an agent proposes.
type CreateApprovalInput struct {
	OrgID       string
	ActorUserID string
	AgentID     string
	RunID       string
	ActionType  string
	Title       string
	Detail      string
	Payload     []byte
}

// CreateApproval records a pending approval. The agent never executes the action —
// it waits for a human (spec §3.I, §10).
func (s *Store) CreateApproval(ctx context.Context, in CreateApprovalInput) (string, error) {
	approvalID := id.NewUUID()
	payload := in.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`INSERT INTO agent_approvals
			   (id, organization_id, agent_id, run_id, action_type, title, detail, payload, status)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8::jsonb, 'pending')`,
			approvalID, in.OrgID, in.AgentID, nullableUUID(in.RunID), in.ActionType,
			in.Title, in.Detail, string(payload))
		if err != nil {
			return fmt.Errorf("store: create approval: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return approvalID, nil
}

const approvalSelect = `
	SELECT ap.id::text, ap.agent_id::text, coalesce(a.name,''), coalesce(ap.run_id::text,''),
	       ap.action_type, ap.title, ap.detail, ap.payload, ap.status,
	       coalesce(u.name, u.email, ''), ap.decided_at, ap.note, ap.created_at
	FROM agent_approvals ap
	LEFT JOIN agents a ON a.id = ap.agent_id
	LEFT JOIN users u ON u.id = ap.decided_by`

func scanApproval(row pgx.Row) (AgentApproval, error) {
	var ap AgentApproval
	err := row.Scan(&ap.ID, &ap.AgentID, &ap.AgentName, &ap.RunID, &ap.ActionType, &ap.Title,
		&ap.Detail, &ap.Payload, &ap.Status, &ap.DecidedByName, &ap.DecidedAt, &ap.Note, &ap.CreatedAt)
	return ap, err
}

// ListApprovals returns the org's approvals, newest first. status filters ("" => all).
func (s *Store) ListApprovals(ctx context.Context, orgID, actorUserID, status string, limit int) ([]AgentApproval, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	var out []AgentApproval
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		q := approvalSelect
		args := []any{limit}
		if status != "" {
			q += ` WHERE ap.status = $2`
			args = append(args, status)
		}
		q += ` ORDER BY ap.created_at DESC LIMIT $1`
		rows, err := tx.Query(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: list approvals: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			ap, err := scanApproval(rows)
			if err != nil {
				return fmt.Errorf("store: scan approval: %w", err)
			}
			out = append(out, ap)
		}
		return rows.Err()
	})
	return out, err
}

// PendingApprovalCount is the sidebar badge: approvals awaiting a human decision.
func (s *Store) PendingApprovalCount(ctx context.Context, orgID, actorUserID string) (int, error) {
	var n int
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT count(*) FROM agent_approvals WHERE status = 'pending'`).Scan(&n)
	})
	return n, err
}

// DecideApproval approves or rejects a pending approval. Approving marks it
// 'executed' and logs the delivery intent (recipients) — actual outward delivery
// (email/Slack) is deferred, like Phase 8 alerts and Phase 10 reports. The decision
// is a human judgement, recorded in the audit trail (spec §3.I, §10).
func (s *Store) DecideApproval(ctx context.Context, orgID, actorUserID, approvalID, decision, note, correlationID string) (AgentApproval, error) {
	var ap AgentApproval
	// Approving a proposal records that a human authorized it; we mark it executed to
	// reflect that the authorized action has been carried out as far as the system
	// goes (delivery intent is logged; real delivery is a later phase).
	newStatus := "rejected"
	if decision == "approve" {
		newStatus = "executed"
	}
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE agent_approvals
			 SET status = $2, decided_by = $3::uuid, decided_at = now(), note = $4
			 WHERE id = $1::uuid AND status = 'pending'`,
			approvalID, newStatus, actorUserID, note)
		if err != nil {
			return fmt.Errorf("store: decide approval: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		ap, err = scanApproval(tx.QueryRow(ctx, approvalSelect+` WHERE ap.id = $1::uuid`, approvalID))
		if err != nil {
			return err
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "agent_action." + newStatus,
			ResourceType: "agent_approval", ResourceID: approvalID, CorrelationID: correlationID,
			Metadata: map[string]any{"action_type": ap.ActionType, "agent_id": ap.AgentID},
		})
	})
	if err != nil {
		return AgentApproval{}, err
	}
	return ap, nil
}

// --- Scheduler support ---------------------------------------------------

// DueAgents reads enabled, scheduled agents whose next run is due, across all tenants
// (bypass-scoped), each paired with its creator to act as.
func (s *Store) DueAgents(ctx context.Context, limit int) ([]DueAgent, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var out []DueAgent
	err := s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT id::text, organization_id::text, coalesce(created_by::text,''), cadence
			 FROM agents
			 WHERE enabled AND cadence <> 'manual'
			   AND next_run_at IS NOT NULL AND next_run_at <= now()
			 ORDER BY next_run_at
			 LIMIT $1`, limit)
		if err != nil {
			return fmt.Errorf("store: due agents: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var d DueAgent
			if err := rows.Scan(&d.ID, &d.OrgID, &d.ActorUserID, &d.Cadence); err != nil {
				return fmt.Errorf("store: scan due agent: %w", err)
			}
			if d.ActorUserID != "" {
				out = append(out, d)
			}
		}
		return rows.Err()
	})
	return out, err
}
