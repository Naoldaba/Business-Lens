-- +goose Up
-- Phase 11: Forecasting & What-If Analysis
-- (docs/implementation_plan.md Phase 11; spec §3.F, §10).
--
-- A forecast is a saved, governed definition: a time-aware metric projected a set
-- horizon ahead, at a confidence level, optionally with a what-if adjustment. The
-- projection itself is produced by the Python AI service from the metric's
-- aggregated series — business rows stay in the Go plane — and is ALWAYS an
-- estimate: it carries a confidence band and explicit assumptions and is never
-- presented as a fact (spec §10).
--
-- A forecast_run is one stored snapshot. Because it persists the predicted points,
-- later actuals can be compared against them for forecast-vs-actual accuracy
-- tracking (spec §3.F). Generation is idempotent on (forecast_id, period_key): a
-- scheduled period is snapshotted once.
--
-- Both tables carry organization_id and use the Phase 1 RLS model. The forecasts
-- SELECT/UPDATE policies additionally admit the background scheduler
-- (app.bypass_rls), which finds due forecasts across tenants and then refreshes
-- each inside its own organization's scope — the same pattern as reports.

-- --------------------------------------------------------------------------
-- Forecast definitions
-- --------------------------------------------------------------------------

CREATE TABLE forecasts (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    -- The governed metric to project. CASCADE: a forecast is meaningless once its
    -- metric is gone.
    metric_id        UUID NOT NULL REFERENCES metrics (id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    -- The time grain the metric is bucketed at for the projection.
    grain            TEXT NOT NULL DEFAULT 'month'
                       CHECK (grain IN ('day', 'week', 'month', 'quarter', 'year')),
    -- Periods ahead to project (bounded by the handler and the AI service).
    horizon          INT NOT NULL DEFAULT 6 CHECK (horizon > 0 AND horizon <= 36),
    -- Two-sided confidence level for the band, as a fraction in (0,1).
    confidence       DOUBLE PRECISION NOT NULL DEFAULT 0.80
                       CHECK (confidence > 0 AND confidence < 1),
    -- Saved what-if assumption applied to the expected path (percent). 0 = none.
    adjustment_pct   DOUBLE PRECISION NOT NULL DEFAULT 0,
    -- How often the scheduler re-snapshots this forecast (for accuracy tracking).
    cadence          TEXT NOT NULL DEFAULT 'manual'
                       CHECK (cadence IN ('manual', 'daily', 'weekly', 'monthly')),
    enabled          BOOLEAN NOT NULL DEFAULT true,
    last_run_at      TIMESTAMPTZ,
    next_run_at      TIMESTAMPTZ,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX forecasts_org_idx ON forecasts (organization_id, updated_at DESC);
CREATE INDEX forecasts_due_idx ON forecasts (enabled, next_run_at);

-- --------------------------------------------------------------------------
-- Forecast run snapshots
-- --------------------------------------------------------------------------

CREATE TABLE forecast_runs (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    forecast_id      UUID NOT NULL REFERENCES forecasts (id) ON DELETE CASCADE,
    metric_id        UUID REFERENCES metrics (id) ON DELETE SET NULL,
    grain            TEXT NOT NULL DEFAULT 'month',
    horizon          INT NOT NULL DEFAULT 6,
    -- Forecasting method the AI service used + its back-tested accuracy (MAPE %),
    -- so a snapshot records how it was produced (spec §9).
    method           TEXT NOT NULL DEFAULT '',
    backtest_mape    DOUBLE PRECISION NOT NULL DEFAULT -1,
    -- The projection body: recent history, predicted points (period, expected,
    -- lower, upper, best, worst), scenarios, and assumptions. Persisting the
    -- predicted points is what enables forecast-vs-actual accuracy tracking.
    content          JSONB NOT NULL DEFAULT '{}',
    -- Idempotency bucket for the run's period (e.g. '2026-W51', '2026-12', or a
    -- timestamp for a manual run).
    period_key       TEXT NOT NULL,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- One snapshot per forecast per period: the idempotency guarantee.
    UNIQUE (forecast_id, period_key)
);

CREATE INDEX forecast_runs_org_idx ON forecast_runs (organization_id, created_at DESC);
CREATE INDEX forecast_runs_forecast_idx ON forecast_runs (forecast_id, created_at DESC);

-- --------------------------------------------------------------------------
-- Row-Level Security
-- --------------------------------------------------------------------------

ALTER TABLE forecasts ENABLE ROW LEVEL SECURITY;
ALTER TABLE forecasts FORCE ROW LEVEL SECURITY;
CREATE POLICY forecasts_select ON forecasts FOR SELECT
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org()))
           OR app_bypass_rls());
CREATE POLICY forecasts_insert ON forecasts FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY forecasts_update ON forecasts FOR UPDATE
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls())
    WITH CHECK ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY forecasts_delete ON forecasts FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE forecast_runs ENABLE ROW LEVEL SECURITY;
ALTER TABLE forecast_runs FORCE ROW LEVEL SECURITY;
CREATE POLICY forecast_runs_select ON forecast_runs FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY forecast_runs_insert ON forecast_runs FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- +goose Down
DROP TABLE IF EXISTS forecast_runs;
DROP TABLE IF EXISTS forecasts;
