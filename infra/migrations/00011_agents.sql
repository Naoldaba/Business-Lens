-- +goose Up
-- Phase 12: Proactive AI Analyst & Agents
-- (docs/implementation_plan.md Phase 12; spec §3.I, §6, §10).
--
-- An agent is a configured, bounded worker that runs on a schedule (or on demand)
-- to monitor KPIs, prepare briefings, or investigate anomalies. It operates ENTIRELY
-- read-only within a step budget: it resolves governed metrics and reads detected
-- insights through the same Go-plane paths every other surface uses. It NEVER takes a
-- consequential action on its own — anything outward-facing (sending a briefing,
-- notifying recipients) is recorded as an agent_approval that a human must approve
-- first (spec §3.I, §10). Human-controlled autonomy.
--
-- Every run logs each step — its plan, the metrics it read, the signals it found, and
-- its outcome — to agent_steps, so an agent's activity is fully auditable (spec §6).
--
-- All four tables carry organization_id and use the Phase 1 RLS model. The agents
-- SELECT/UPDATE policies additionally admit the background scheduler (app.bypass_rls),
-- which finds due agents across tenants and then runs each inside its own
-- organization's scope — the same pattern as reports and forecasts.

-- --------------------------------------------------------------------------
-- Agent definitions
-- --------------------------------------------------------------------------

CREATE TABLE agents (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    -- monitoring: watch scoped KPIs and surface what needs attention.
    -- briefing:   compile a plain-language briefing of scoped KPIs.
    -- investigation: gather evidence around a focus metric (hypotheses, not causes).
    agent_type       TEXT NOT NULL
                       CHECK (agent_type IN ('monitoring', 'briefing', 'investigation')),
    -- Plain-language goal shown in the control center and logged with each run.
    goal             TEXT NOT NULL DEFAULT '',
    -- Scope & options: {metric_ids: [...], focus_metric_id, recipients: [...]}.
    config           JSONB NOT NULL DEFAULT '{}',
    cadence          TEXT NOT NULL DEFAULT 'manual'
                       CHECK (cadence IN ('manual', 'hourly', 'daily', 'weekly')),
    -- Step budget: the run stops after this many steps (spec §3.I: bounded agents).
    max_steps        INT NOT NULL DEFAULT 25 CHECK (max_steps > 0 AND max_steps <= 200),
    -- Whether the agent may PROPOSE consequential actions. Even when true, the action
    -- is only ever an agent_approval awaiting a human — the agent never executes it.
    can_propose_actions BOOLEAN NOT NULL DEFAULT false,
    enabled          BOOLEAN NOT NULL DEFAULT true,
    last_run_at      TIMESTAMPTZ,
    next_run_at      TIMESTAMPTZ,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX agents_org_idx ON agents (organization_id, updated_at DESC);
CREATE INDEX agents_due_idx ON agents (enabled, next_run_at);

-- --------------------------------------------------------------------------
-- Agent runs
-- --------------------------------------------------------------------------

CREATE TABLE agent_runs (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    agent_id         UUID NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    trigger          TEXT NOT NULL DEFAULT 'manual'
                       CHECK (trigger IN ('manual', 'scheduled')),
    status           TEXT NOT NULL DEFAULT 'running'
                       CHECK (status IN ('running', 'completed', 'failed')),
    summary          TEXT NOT NULL DEFAULT '',
    -- How many steps the run logged, and how many approvals it proposed.
    steps_count      INT NOT NULL DEFAULT 0,
    proposals_count  INT NOT NULL DEFAULT 0,
    started_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at      TIMESTAMPTZ,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL
);

CREATE INDEX agent_runs_org_idx ON agent_runs (organization_id, started_at DESC);
CREATE INDEX agent_runs_agent_idx ON agent_runs (agent_id, started_at DESC);

-- --------------------------------------------------------------------------
-- Agent steps (the activity log)
-- --------------------------------------------------------------------------

CREATE TABLE agent_steps (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    run_id           UUID NOT NULL REFERENCES agent_runs (id) ON DELETE CASCADE,
    seq              INT NOT NULL,
    -- plan|query|metric|insight|finding|proposal|note|error
    step_type        TEXT NOT NULL,
    title            TEXT NOT NULL DEFAULT '',
    detail           TEXT NOT NULL DEFAULT '',
    -- The evidence behind the step (figures read, SQL, metric key, insight payload),
    -- so every step cites its data (spec §6, §4).
    data             JSONB NOT NULL DEFAULT '{}',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (run_id, seq)
);

CREATE INDEX agent_steps_run_idx ON agent_steps (run_id, seq);

-- --------------------------------------------------------------------------
-- Agent approvals (the human-in-the-loop gate)
-- --------------------------------------------------------------------------

CREATE TABLE agent_approvals (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    agent_id         UUID NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    run_id           UUID REFERENCES agent_runs (id) ON DELETE SET NULL,
    -- The consequential action the agent proposes but may not perform itself.
    action_type      TEXT NOT NULL,
    title            TEXT NOT NULL DEFAULT '',
    detail           TEXT NOT NULL DEFAULT '',
    -- The action's content (e.g. the briefing text, the recipients) for the reviewer.
    payload          JSONB NOT NULL DEFAULT '{}',
    status           TEXT NOT NULL DEFAULT 'pending'
                       CHECK (status IN ('pending', 'approved', 'rejected', 'executed')),
    decided_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    decided_at       TIMESTAMPTZ,
    note             TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX agent_approvals_org_idx ON agent_approvals (organization_id, created_at DESC);
CREATE INDEX agent_approvals_pending_idx ON agent_approvals (organization_id, status);

-- --------------------------------------------------------------------------
-- Row-Level Security
-- --------------------------------------------------------------------------

ALTER TABLE agents ENABLE ROW LEVEL SECURITY;
ALTER TABLE agents FORCE ROW LEVEL SECURITY;
CREATE POLICY agents_select ON agents FOR SELECT
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org()))
           OR app_bypass_rls());
CREATE POLICY agents_insert ON agents FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY agents_update ON agents FOR UPDATE
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls())
    WITH CHECK ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY agents_delete ON agents FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE agent_runs ENABLE ROW LEVEL SECURITY;
ALTER TABLE agent_runs FORCE ROW LEVEL SECURITY;
CREATE POLICY agent_runs_select ON agent_runs FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY agent_runs_insert ON agent_runs FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY agent_runs_update ON agent_runs FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE agent_steps ENABLE ROW LEVEL SECURITY;
ALTER TABLE agent_steps FORCE ROW LEVEL SECURITY;
CREATE POLICY agent_steps_select ON agent_steps FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY agent_steps_insert ON agent_steps FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE agent_approvals ENABLE ROW LEVEL SECURITY;
ALTER TABLE agent_approvals FORCE ROW LEVEL SECURITY;
CREATE POLICY agent_approvals_select ON agent_approvals FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY agent_approvals_insert ON agent_approvals FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY agent_approvals_update ON agent_approvals FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- +goose Down
DROP TABLE IF EXISTS agent_approvals;
DROP TABLE IF EXISTS agent_steps;
DROP TABLE IF EXISTS agent_runs;
DROP TABLE IF EXISTS agents;
