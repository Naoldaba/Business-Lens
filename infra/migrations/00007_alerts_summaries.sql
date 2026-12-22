-- +goose Up
-- Phase 8: scheduled KPI alerts & AI weekly summaries
-- (docs/implementation_plan.md Phase 8; spec §3.E subset, §3.G subset, §7.8).
--
-- An alert subscribes a governed metric to a threshold on a cadence. A scheduler
-- evaluates due alerts, resolving the metric through the semantic layer (spec §10)
-- and recording one event per evaluation period. The (alert_id, period_key) unique
-- constraint makes evaluation idempotent: a breach that is still breached in the
-- same period never produces a second alert (spec §7.8 acceptance), even if the
-- scheduler retries. A weekly summary is a grounded, evidence-cited digest of the
-- org's KPI performance over a comparison period (spec §3.G subset).
--
-- All three tables carry organization_id and are protected by the same Row-Level
-- Security model as Phases 1–6. The alerts SELECT policy additionally admits the
-- narrowly-scoped background scheduler (app.bypass_rls), which reads due alerts
-- across tenants and then evaluates each one inside its own organization's scope.

-- --------------------------------------------------------------------------
-- Alert subscriptions
-- --------------------------------------------------------------------------

CREATE TABLE alerts (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    -- The governed metric the alert watches. CASCADE: the subscription is
    -- meaningless once its metric is gone.
    metric_id        UUID NOT NULL REFERENCES metrics (id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    -- Threshold comparison: breach when metric <op> threshold holds.
    comparison       TEXT NOT NULL
                       CHECK (comparison IN ('gt', 'gte', 'lt', 'lte', 'eq', 'neq')),
    threshold        DOUBLE PRECISION NOT NULL,
    -- Evaluation cadence.
    cadence          TEXT NOT NULL DEFAULT 'daily'
                       CHECK (cadence IN ('hourly', 'daily', 'weekly')),
    -- Email recipients for the notification (delivery is logged in dev).
    recipients       TEXT[] NOT NULL DEFAULT '{}',
    enabled          BOOLEAN NOT NULL DEFAULT true,
    last_value       DOUBLE PRECISION,
    last_evaluated_at TIMESTAMPTZ,
    -- When the scheduler should next consider this alert. NULL => due immediately.
    next_run_at      TIMESTAMPTZ,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX alerts_org_idx ON alerts (organization_id, created_at DESC);
-- The scheduler scans for due, enabled alerts across tenants.
CREATE INDEX alerts_due_idx ON alerts (enabled, next_run_at);

CREATE TABLE alert_events (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    alert_id         UUID NOT NULL REFERENCES alerts (id) ON DELETE CASCADE,
    -- Idempotency bucket for the evaluation period (e.g. '2026-12-21' for daily).
    -- A breach recurring within the same bucket is recorded once (spec §7.8).
    period_key       TEXT NOT NULL,
    -- 'breach' when the condition held, 'ok' when it cleared (first clear only).
    status           TEXT NOT NULL CHECK (status IN ('breach', 'ok')),
    value            DOUBLE PRECISION,
    threshold        DOUBLE PRECISION NOT NULL,
    comparison       TEXT NOT NULL,
    message          TEXT NOT NULL DEFAULT '',
    acknowledged     BOOLEAN NOT NULL DEFAULT false,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- Exactly one event per alert per period: the idempotency guarantee.
    UNIQUE (alert_id, period_key)
);

CREATE INDEX alert_events_org_idx ON alert_events (organization_id, created_at DESC);

-- --------------------------------------------------------------------------
-- AI weekly summaries
-- --------------------------------------------------------------------------

CREATE TABLE weekly_summaries (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    period_start     DATE NOT NULL,
    period_end       DATE NOT NULL,
    headline         TEXT NOT NULL DEFAULT '',
    summary          TEXT NOT NULL DEFAULT '',
    -- Per-metric figures, comparison periods, and source references the prose is
    -- built from — so every statement cites its data (spec §4, §7.8 acceptance).
    payload          JSONB NOT NULL DEFAULT '{}',
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- One summary per org per period; regenerating replaces it.
    UNIQUE (organization_id, period_start)
);

CREATE INDEX weekly_summaries_org_idx ON weekly_summaries (organization_id, period_start DESC);

-- --------------------------------------------------------------------------
-- Row-Level Security
-- --------------------------------------------------------------------------

ALTER TABLE alerts ENABLE ROW LEVEL SECURITY;
ALTER TABLE alerts FORCE ROW LEVEL SECURITY;
-- Members see their org's alerts; the background scheduler (bypass) reads due
-- alerts across tenants to evaluate them.
CREATE POLICY alerts_select ON alerts FOR SELECT
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org()))
           OR app_bypass_rls());
CREATE POLICY alerts_insert ON alerts FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY alerts_update ON alerts FOR UPDATE
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls())
    WITH CHECK ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY alerts_delete ON alerts FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE alert_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE alert_events FORCE ROW LEVEL SECURITY;
CREATE POLICY alert_events_select ON alert_events FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY alert_events_insert ON alert_events FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY alert_events_update ON alert_events FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE weekly_summaries ENABLE ROW LEVEL SECURITY;
ALTER TABLE weekly_summaries FORCE ROW LEVEL SECURITY;
CREATE POLICY weekly_summaries_select ON weekly_summaries FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY weekly_summaries_insert ON weekly_summaries FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY weekly_summaries_update ON weekly_summaries FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- +goose Down
DROP TABLE IF EXISTS weekly_summaries;
DROP TABLE IF EXISTS alert_events;
DROP TABLE IF EXISTS alerts;
