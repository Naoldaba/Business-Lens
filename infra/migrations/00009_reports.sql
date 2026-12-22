-- +goose Up
-- Phase 10: Reports Center (docs/implementation_plan.md Phase 10; spec §3.G full).
--
-- A report is a saved, governed definition — an ordered set of sections, each
-- referencing a governed metric, the AI weekly summary, or the open insights — on
-- a cadence (manual | daily | weekly | monthly). A report_run is one generated
-- snapshot: its content is resolved in the Go plane under the org's scope and
-- stored with the figures and SQL behind every section, so a report cites its data
-- like every other surface (spec §4). Generation is idempotent on
-- (report_id, period_key): a scheduled period is generated once.
--
-- Both tables carry organization_id and use the Phase 1 RLS model. The reports
-- SELECT policy additionally admits the background scheduler (app.bypass_rls),
-- which finds due reports across tenants and then generates each inside its own
-- organization's scope — the same pattern as alerts and insights.

-- --------------------------------------------------------------------------
-- Report definitions
-- --------------------------------------------------------------------------

CREATE TABLE reports (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    -- Shapes the default framing; the sections are what actually render.
    report_type      TEXT NOT NULL DEFAULT 'custom'
                       CHECK (report_type IN ('executive', 'department', 'operational', 'custom')),
    cadence          TEXT NOT NULL DEFAULT 'manual'
                       CHECK (cadence IN ('manual', 'daily', 'weekly', 'monthly')),
    -- Ordered sections: [{type:'heading'|'metric'|'summary'|'insights', title,
    -- metric_id?, time_grain?, group_by?}]. Sections reference governed objects —
    -- never raw SQL — so a report resolves one meaning per metric (spec §10).
    sections         JSONB NOT NULL DEFAULT '[]',
    recipients       TEXT[] NOT NULL DEFAULT '{}',
    enabled          BOOLEAN NOT NULL DEFAULT true,
    last_run_at      TIMESTAMPTZ,
    -- When the scheduler should next generate this report. NULL => not scheduled.
    next_run_at      TIMESTAMPTZ,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX reports_org_idx ON reports (organization_id, updated_at DESC);
CREATE INDEX reports_due_idx ON reports (enabled, next_run_at);

CREATE TABLE report_runs (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    report_id        UUID NOT NULL REFERENCES reports (id) ON DELETE CASCADE,
    period_start     DATE,
    period_end       DATE,
    -- Idempotency bucket for the run's period (e.g. '2026-W51', '2026-12', or a
    -- timestamp for a manual run).
    period_key       TEXT NOT NULL,
    title            TEXT NOT NULL DEFAULT '',
    -- The resolved sections with their data, SQL, and evidence — the report's body.
    content          JSONB NOT NULL DEFAULT '{}',
    status           TEXT NOT NULL DEFAULT 'generated'
                       CHECK (status IN ('generated', 'delivered', 'failed')),
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- One run per report per period: the idempotency guarantee.
    UNIQUE (report_id, period_key)
);

CREATE INDEX report_runs_org_idx ON report_runs (organization_id, created_at DESC);
CREATE INDEX report_runs_report_idx ON report_runs (report_id, created_at DESC);

-- --------------------------------------------------------------------------
-- Row-Level Security
-- --------------------------------------------------------------------------

ALTER TABLE reports ENABLE ROW LEVEL SECURITY;
ALTER TABLE reports FORCE ROW LEVEL SECURITY;
CREATE POLICY reports_select ON reports FOR SELECT
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org()))
           OR app_bypass_rls());
CREATE POLICY reports_insert ON reports FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY reports_update ON reports FOR UPDATE
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls())
    WITH CHECK ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY reports_delete ON reports FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE report_runs ENABLE ROW LEVEL SECURITY;
ALTER TABLE report_runs FORCE ROW LEVEL SECURITY;
CREATE POLICY report_runs_select ON report_runs FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY report_runs_insert ON report_runs FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY report_runs_update ON report_runs FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- +goose Down
DROP TABLE IF EXISTS report_runs;
DROP TABLE IF EXISTS reports;
