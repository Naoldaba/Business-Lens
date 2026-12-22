-- +goose Up
-- Phase 9: Automated Insights & Anomaly Detection
-- (docs/implementation_plan.md Phase 9; spec §3.E full, §10).
--
-- The insight engine resolves each governed metric to a bounded time series
-- through the semantic layer (business rows stay in the Go plane) and asks the
-- Python AI service to detect statistical signals: spikes, drops, outliers,
-- trends, period-over-period and vs-target movements, and cross-metric
-- correlations. Each detected signal is stored as an `insight` and is ALWAYS a
-- hypothesis — a statistical observation to investigate, never a confirmed cause
-- (spec §7, §10). A governed `metric_target` lets the engine compare actuals to a
-- target/budget.
--
-- Idempotency: the engine buckets each signal by (metric_id, kind, period_key),
-- so a signal that persists across sweeps within the same period is recorded once
-- — the same guarantee the Phase 8 alerts use.
--
-- Both tables carry organization_id and are protected by the Phase 1 RLS model.
-- The insights SELECT policy additionally admits the narrowly-scoped background
-- scheduler (app.bypass_rls), which generates insights across tenants and then
-- writes each inside its own organization's scope — the same pattern as alerts.

-- --------------------------------------------------------------------------
-- Governed metric targets / budgets
-- --------------------------------------------------------------------------

CREATE TABLE metric_targets (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    metric_id        UUID NOT NULL REFERENCES metrics (id) ON DELETE CASCADE,
    target_value     DOUBLE PRECISION NOT NULL,
    -- 'gte' => the metric should be AT LEAST the target; 'lte' => AT MOST.
    comparison       TEXT NOT NULL DEFAULT 'gte'
                       CHECK (comparison IN ('gte', 'lte')),
    note             TEXT NOT NULL DEFAULT '',
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- One governed target per metric per org.
    UNIQUE (organization_id, metric_id)
);

CREATE INDEX metric_targets_org_idx ON metric_targets (organization_id);

-- --------------------------------------------------------------------------
-- Detected insights
-- --------------------------------------------------------------------------

CREATE TABLE insights (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    -- The governed metric the signal is about. CASCADE: a signal is meaningless
    -- once its metric is gone.
    metric_id        UUID REFERENCES metrics (id) ON DELETE CASCADE,
    metric_key       TEXT NOT NULL DEFAULT '',
    -- spike|drop|outlier|trend_up|trend_down|vs_target|vs_prior|correlation|seasonality
    kind             TEXT NOT NULL,
    severity         TEXT NOT NULL DEFAULT 'info'
                       CHECK (severity IN ('info', 'warning', 'critical')),
    headline         TEXT NOT NULL DEFAULT '',
    detail           TEXT NOT NULL DEFAULT '',
    -- A detected signal is a statistical hypothesis, never a confirmed cause
    -- (spec §10). Stored explicitly so the UI can always label it as such.
    is_hypothesis    BOOLEAN NOT NULL DEFAULT true,
    -- 'open' when newly detected, 'dismissed' (not actionable) or 'confirmed'
    -- (a human validated the hypothesis) after triage.
    status           TEXT NOT NULL DEFAULT 'open'
                       CHECK (status IN ('open', 'dismissed', 'confirmed')),
    -- The measured figures behind the signal (value, baseline, delta_pct, score,
    -- grain, related_metric_key, method_version) so every statement cites its data.
    payload          JSONB NOT NULL DEFAULT '{}',
    -- Idempotency bucket: the period the signal is anchored to (e.g. '2026-12').
    period_key       TEXT NOT NULL DEFAULT '',
    detected_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    reviewed_by      UUID REFERENCES users (id) ON DELETE SET NULL,
    reviewed_at      TIMESTAMPTZ,

    -- Exactly one insight per metric per kind per period: the idempotency guarantee.
    UNIQUE (metric_id, kind, period_key)
);

CREATE INDEX insights_org_idx ON insights (organization_id, detected_at DESC);
CREATE INDEX insights_open_idx ON insights (organization_id, status);

-- --------------------------------------------------------------------------
-- Anomaly-triggered alerts: extend Phase 8 alerts with a kind + severity gate
-- --------------------------------------------------------------------------
-- A 'threshold' alert keeps the Phase 8 behaviour (metric <op> threshold). An
-- 'anomaly' alert fires from the insight engine when a new insight for its metric
-- meets min_severity. threshold/comparison stay NOT NULL (unused for anomaly
-- alerts) to avoid rewriting the Phase 8 columns; the handlers default them.

ALTER TABLE alerts
    ADD COLUMN kind TEXT NOT NULL DEFAULT 'threshold'
        CHECK (kind IN ('threshold', 'anomaly')),
    ADD COLUMN min_severity TEXT NOT NULL DEFAULT 'warning'
        CHECK (min_severity IN ('info', 'warning', 'critical'));

-- --------------------------------------------------------------------------
-- Row-Level Security
-- --------------------------------------------------------------------------

ALTER TABLE metric_targets ENABLE ROW LEVEL SECURITY;
ALTER TABLE metric_targets FORCE ROW LEVEL SECURITY;
CREATE POLICY metric_targets_select ON metric_targets FOR SELECT
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org()))
           OR app_bypass_rls());
CREATE POLICY metric_targets_insert ON metric_targets FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY metric_targets_update ON metric_targets FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY metric_targets_delete ON metric_targets FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- The background insight/report scheduler discovers which organizations have
-- published metrics across tenants. Add a permissive bypass-only SELECT policy on
-- metrics so that narrowly-scoped read works (ORed with the existing tenant policy;
-- app.bypass_rls is only ever set by the store's internal scheduler transactions).
CREATE POLICY metrics_select_bypass ON metrics FOR SELECT USING (app_bypass_rls());

ALTER TABLE insights ENABLE ROW LEVEL SECURITY;
ALTER TABLE insights FORCE ROW LEVEL SECURITY;
-- Members see their org's insights; the background scheduler (bypass) generates
-- them across tenants and then writes each inside its own organization's scope.
CREATE POLICY insights_select ON insights FOR SELECT
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org()))
           OR app_bypass_rls());
CREATE POLICY insights_insert ON insights FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY insights_update ON insights FOR UPDATE
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls())
    WITH CHECK ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY insights_delete ON insights FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- +goose Down
DROP POLICY IF EXISTS metrics_select_bypass ON metrics;
ALTER TABLE alerts DROP COLUMN IF EXISTS min_severity;
ALTER TABLE alerts DROP COLUMN IF EXISTS kind;
DROP TABLE IF EXISTS insights;
DROP TABLE IF EXISTS metric_targets;
