-- +goose Up
-- Phase 13: Controlled Business Actions
-- (docs/implementation_plan.md Phase 13; spec §3.J, §4, §10).
--
-- This phase lets the product move from analysis to *action* — but every
-- consequential action is gated, previewable, and reversible where supported.
-- The invariants (spec §3.J, §10):
--   * Explicit human approval before any write / financial / external action.
--   * A dry-run preview is computed BEFORE execution and stored on the request,
--     so a human sees exactly what will happen.
--   * Execution records a rollback reference where the effect is reversible
--     (e.g. a created task), so an approved action can be undone.
--   * Every create / approve / execute / rollback is written to the audit log.
--
-- Four tables, all tenant-scoped with the Phase 1 RLS model. action_requests and
-- workflows additionally admit the background scheduler (app.bypass_rls) so due
-- workflows can be swept across tenants, then evaluated inside each org's scope —
-- the same pattern as alerts, reports, forecasts and agents.

-- --------------------------------------------------------------------------
-- Action destinations — the "connected tools" an action can target
-- --------------------------------------------------------------------------
-- A destination is where an outward action goes. Delivery itself (email, Slack,
-- a webhook) is logged as intent, consistent with the deferred delivery of
-- Phase 8 alerts / Phase 10 reports / Phase 12 agents — real transport is a
-- later hardening step. The 'task' kind is an internal, first-class effect
-- (see tasks below) and is always available without configuration.

CREATE TABLE action_destinations (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    kind             TEXT NOT NULL
                       CHECK (kind IN ('email', 'slack', 'webhook', 'task')),
    -- Non-secret destination config, e.g. {"address":"..."} / {"channel":"#ops"} /
    -- {"url":"https://..."}. Secrets, when a real transport lands, move to the
    -- encrypted credential store (internal/secrets).
    config           JSONB NOT NULL DEFAULT '{}',
    enabled          BOOLEAN NOT NULL DEFAULT true,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (organization_id, name)
);

CREATE INDEX action_destinations_org_idx ON action_destinations (organization_id, created_at DESC);

-- --------------------------------------------------------------------------
-- Tasks — internal follow-up items created from insights or analysis
-- --------------------------------------------------------------------------
-- A task is the one action with a real, fully-reversible in-system effect:
-- creating it inserts a row here; rolling the action back cancels it. Tasks are
-- the "create follow-up tasks from insights" capability (spec §3.J).

CREATE TABLE tasks (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    title            TEXT NOT NULL,
    detail           TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL DEFAULT 'open'
                       CHECK (status IN ('open', 'done', 'cancelled')),
    priority         TEXT NOT NULL DEFAULT 'normal'
                       CHECK (priority IN ('low', 'normal', 'high')),
    -- What prompted the task: insight | analysis | metric | manual, and a free
    -- reference (e.g. the insight id) so the task traces back to its evidence.
    source_type      TEXT NOT NULL DEFAULT 'manual',
    source_ref       TEXT NOT NULL DEFAULT '',
    due_date         DATE,
    assignee_user_id UUID REFERENCES users (id) ON DELETE SET NULL,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at     TIMESTAMPTZ
);

CREATE INDEX tasks_org_idx ON tasks (organization_id, status, created_at DESC);

-- --------------------------------------------------------------------------
-- Action requests — the approval-gated controlled action
-- --------------------------------------------------------------------------

CREATE TABLE action_requests (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    action_type      TEXT NOT NULL
                       CHECK (action_type IN ('create_task', 'draft_email', 'draft_notification',
                                              'push_summary', 'push_metric', 'trigger_workflow')),
    title            TEXT NOT NULL,
    detail           TEXT NOT NULL DEFAULT '',
    -- The destination for an outward action (NULL for create_task).
    destination_id   UUID REFERENCES action_destinations (id) ON DELETE SET NULL,
    -- The action's inputs (recipients, body, metric id, task fields, …).
    payload          JSONB NOT NULL DEFAULT '{}',
    -- The dry-run preview computed before approval: what would happen, with no
    -- side effects. A human reviews this (spec §3.J: dry-run previews).
    preview          JSONB NOT NULL DEFAULT '{}',
    -- draft: being composed. pending: awaiting approval. approved: a human said
    -- yes (transient; execution follows). executed: the effect was carried out.
    -- rejected: a human declined. failed: execution errored. rolled_back: an
    -- executed, reversible action was undone.
    status           TEXT NOT NULL DEFAULT 'pending'
                       CHECK (status IN ('draft', 'pending', 'approved', 'executed',
                                         'rejected', 'failed', 'rolled_back')),
    -- Whether this action needs approval. Writes / financial / external actions
    -- always do (enforced in code); this column records the decision for audit.
    requires_approval BOOLEAN NOT NULL DEFAULT true,
    -- Provenance, so an action traces to the analysis that motivated it.
    source_type      TEXT NOT NULL DEFAULT 'manual',
    source_ref       TEXT NOT NULL DEFAULT '',
    -- Execution outcome: {"ok":true,"task_id":"...","message":"..."} etc.
    result           JSONB NOT NULL DEFAULT '{}',
    -- Reference to the reversible effect, for rollback (e.g. the created task id).
    rollback_ref     TEXT NOT NULL DEFAULT '',
    -- When a workflow created this request, which one (for idempotency + lineage).
    workflow_id      UUID,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    decided_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    decided_at       TIMESTAMPTZ,
    executed_at      TIMESTAMPTZ,
    note             TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX action_requests_org_idx ON action_requests (organization_id, created_at DESC);
CREATE INDEX action_requests_status_idx ON action_requests (organization_id, status);

-- --------------------------------------------------------------------------
-- Workflows — "trigger configured workflows when business conditions are met"
-- --------------------------------------------------------------------------
-- A workflow watches a governed metric against a threshold (or watches for an
-- open insight) and, when the condition holds, QUEUES a pending action_request.
-- It never executes an action on its own — the human approval gate still applies
-- (spec §3.J, §10). Idempotency is per period, like alerts.

CREATE TABLE workflows (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    -- metric_threshold: compare a metric's current value to a threshold.
    -- insight: fire when the metric has an open insight of at least min_severity.
    trigger_type     TEXT NOT NULL DEFAULT 'metric_threshold'
                       CHECK (trigger_type IN ('metric_threshold', 'insight')),
    metric_id        UUID REFERENCES metrics (id) ON DELETE CASCADE,
    comparison       TEXT NOT NULL DEFAULT 'gte'
                       CHECK (comparison IN ('gt', 'gte', 'lt', 'lte', 'eq', 'neq')),
    threshold        DOUBLE PRECISION NOT NULL DEFAULT 0,
    min_severity     TEXT NOT NULL DEFAULT 'warning'
                       CHECK (min_severity IN ('info', 'warning', 'critical')),
    -- The action the workflow proposes when it fires.
    action_type      TEXT NOT NULL
                       CHECK (action_type IN ('create_task', 'draft_email', 'draft_notification',
                                              'push_summary', 'push_metric', 'trigger_workflow')),
    destination_id   UUID REFERENCES action_destinations (id) ON DELETE SET NULL,
    action_payload   JSONB NOT NULL DEFAULT '{}',
    cadence          TEXT NOT NULL DEFAULT 'daily'
                       CHECK (cadence IN ('hourly', 'daily', 'weekly')),
    enabled          BOOLEAN NOT NULL DEFAULT true,
    last_triggered_at TIMESTAMPTZ,
    last_evaluated_at TIMESTAMPTZ,
    next_run_at      TIMESTAMPTZ,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX workflows_org_idx ON workflows (organization_id, updated_at DESC);
CREATE INDEX workflows_due_idx ON workflows (enabled, next_run_at);

-- A workflow fires at most one pending request per (workflow, period); the unique
-- partial index makes re-evaluation within a period idempotent.
CREATE UNIQUE INDEX action_requests_workflow_period_idx
    ON action_requests (workflow_id, (payload ->> 'period_key'))
    WHERE workflow_id IS NOT NULL;

-- --------------------------------------------------------------------------
-- Row-Level Security
-- --------------------------------------------------------------------------

ALTER TABLE action_destinations ENABLE ROW LEVEL SECURITY;
ALTER TABLE action_destinations FORCE ROW LEVEL SECURITY;
CREATE POLICY action_destinations_select ON action_destinations FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY action_destinations_insert ON action_destinations FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY action_destinations_update ON action_destinations FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY action_destinations_delete ON action_destinations FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE tasks ENABLE ROW LEVEL SECURITY;
ALTER TABLE tasks FORCE ROW LEVEL SECURITY;
CREATE POLICY tasks_select ON tasks FOR SELECT
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY tasks_insert ON tasks FOR INSERT
    WITH CHECK ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY tasks_update ON tasks FOR UPDATE
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls())
    WITH CHECK ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY tasks_delete ON tasks FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE action_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE action_requests FORCE ROW LEVEL SECURITY;
CREATE POLICY action_requests_select ON action_requests FOR SELECT
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY action_requests_insert ON action_requests FOR INSERT
    WITH CHECK ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY action_requests_update ON action_requests FOR UPDATE
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls())
    WITH CHECK ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY action_requests_delete ON action_requests FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE workflows ENABLE ROW LEVEL SECURITY;
ALTER TABLE workflows FORCE ROW LEVEL SECURITY;
CREATE POLICY workflows_select ON workflows FOR SELECT
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY workflows_insert ON workflows FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY workflows_update ON workflows FOR UPDATE
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls())
    WITH CHECK ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY workflows_delete ON workflows FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- +goose Down
DROP INDEX IF EXISTS action_requests_workflow_period_idx;
DROP TABLE IF EXISTS workflows;
DROP TABLE IF EXISTS action_requests;
DROP TABLE IF EXISTS tasks;
DROP TABLE IF EXISTS action_destinations;
