-- +goose Up
-- Phase 14: Expanded Connectivity & Hardening
-- (docs/implementation_plan.md Phase 14; spec §3.A full, §4 full, §9).
--
-- Two threads:
--   1. Scheduled syncs — a data source can re-discover/re-ingest on a cadence,
--      with each run recorded in source_syncs for the catalog's sync history.
--      (The connector catalog of additional source types — MySQL, SQL Server,
--      BigQuery, Snowflake, Redshift, Google Sheets, SaaS — is declared in code,
--      internal/connectors/registry.go, with execution for the implemented
--      Postgres/file connectors.)
--   2. Governance hardening — sensitive-data detection & masking at the column
--      level, plus an org governance policy (retention, approved sources/models,
--      masking) that backs the admin controls spec §4 requires.
--
-- Everything stays tenant-scoped under the Phase 1 RLS model. The data_sources
-- SELECT/UPDATE policies additionally admit the scheduler (app.bypass_rls) so due
-- syncs can be found across tenants and then run inside each org's scope, matching
-- alerts/reports/forecasts/agents/workflows.

-- --------------------------------------------------------------------------
-- Scheduled syncs on data sources
-- --------------------------------------------------------------------------

ALTER TABLE data_sources
    ADD COLUMN sync_cadence TEXT NOT NULL DEFAULT 'manual'
        CHECK (sync_cadence IN ('manual', 'hourly', 'daily', 'weekly')),
    -- full: re-introspect/re-ingest everything. incremental: only new rows since
    -- the cursor (bounded; the Postgres connector re-introspects, and incremental
    -- row-diffing is recorded as intent — a later hardening step).
    ADD COLUMN sync_mode TEXT NOT NULL DEFAULT 'full'
        CHECK (sync_mode IN ('full', 'incremental')),
    ADD COLUMN next_sync_at TIMESTAMPTZ;

CREATE INDEX data_sources_sync_due_idx ON data_sources (sync_cadence, next_sync_at);

-- Admit the background scheduler to discover due syncs across tenants.
DROP POLICY data_sources_select ON data_sources;
CREATE POLICY data_sources_select ON data_sources FOR SELECT
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org()))
           OR app_bypass_rls());
DROP POLICY data_sources_update ON data_sources;
CREATE POLICY data_sources_update ON data_sources FOR UPDATE
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls())
    WITH CHECK ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());

-- --------------------------------------------------------------------------
-- Sync history
-- --------------------------------------------------------------------------

CREATE TABLE source_syncs (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    source_id        UUID NOT NULL REFERENCES data_sources (id) ON DELETE CASCADE,
    trigger          TEXT NOT NULL DEFAULT 'manual'
                       CHECK (trigger IN ('manual', 'scheduled')),
    mode             TEXT NOT NULL DEFAULT 'full',
    status           TEXT NOT NULL DEFAULT 'running'
                       CHECK (status IN ('running', 'completed', 'failed')),
    datasets_count   INT NOT NULL DEFAULT 0,
    rows_count       BIGINT NOT NULL DEFAULT 0,
    message          TEXT NOT NULL DEFAULT '',
    started_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at      TIMESTAMPTZ
);

CREATE INDEX source_syncs_source_idx ON source_syncs (source_id, started_at DESC);

ALTER TABLE source_syncs ENABLE ROW LEVEL SECURITY;
ALTER TABLE source_syncs FORCE ROW LEVEL SECURITY;
CREATE POLICY source_syncs_select ON source_syncs FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY source_syncs_insert ON source_syncs FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY source_syncs_update ON source_syncs FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- --------------------------------------------------------------------------
-- Column sensitivity & masking (spec §4: sensitive-data detection + masking)
-- --------------------------------------------------------------------------
-- Columns are auto-classified at discovery (internal/governance) and may be
-- overridden by an admin. When masking is enabled by org policy, sample values
-- and row evidence for a classified column are masked in the Go plane before they
-- leave the tenant boundary.

ALTER TABLE dataset_columns
    ADD COLUMN sensitivity TEXT NOT NULL DEFAULT 'none'
        CHECK (sensitivity IN ('none', 'pii', 'sensitive', 'restricted')),
    ADD COLUMN sensitivity_source TEXT NOT NULL DEFAULT 'auto'
        CHECK (sensitivity_source IN ('auto', 'manual')),
    ADD COLUMN masking TEXT NOT NULL DEFAULT 'none'
        CHECK (masking IN ('none', 'mask', 'hash', 'redact'));

-- --------------------------------------------------------------------------
-- Org governance policy (spec §4: admin controls, retention/export)
-- --------------------------------------------------------------------------

CREATE TABLE governance_settings (
    organization_id     UUID PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    -- Data retention for generated artifacts (0 = keep indefinitely). Advisory in
    -- this phase; enforcement by a retention job is a later step.
    retention_days      INT NOT NULL DEFAULT 0 CHECK (retention_days >= 0),
    -- When true, classified columns are masked in samples/evidence before leaving
    -- the Go plane.
    masking_enabled     BOOLEAN NOT NULL DEFAULT true,
    -- When false, result/dashboard export is withheld for non-admins.
    export_enabled      BOOLEAN NOT NULL DEFAULT true,
    -- Admin allow-lists: approved connector kinds and approved LLM models.
    approved_source_kinds JSONB NOT NULL DEFAULT '["postgres","file"]',
    approved_models     JSONB NOT NULL DEFAULT '[]',
    updated_by          UUID REFERENCES users (id) ON DELETE SET NULL,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE governance_settings ENABLE ROW LEVEL SECURITY;
ALTER TABLE governance_settings FORCE ROW LEVEL SECURITY;
CREATE POLICY governance_settings_select ON governance_settings FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY governance_settings_insert ON governance_settings FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY governance_settings_update ON governance_settings FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- +goose Down
DROP TABLE IF EXISTS governance_settings;
ALTER TABLE dataset_columns
    DROP COLUMN IF EXISTS sensitivity,
    DROP COLUMN IF EXISTS sensitivity_source,
    DROP COLUMN IF EXISTS masking;
DROP TABLE IF EXISTS source_syncs;
DROP POLICY IF EXISTS data_sources_select ON data_sources;
CREATE POLICY data_sources_select ON data_sources FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
DROP POLICY IF EXISTS data_sources_update ON data_sources;
CREATE POLICY data_sources_update ON data_sources FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
DROP INDEX IF EXISTS data_sources_sync_due_idx;
ALTER TABLE data_sources
    DROP COLUMN IF EXISTS sync_cadence,
    DROP COLUMN IF EXISTS sync_mode,
    DROP COLUMN IF EXISTS next_sync_at;
