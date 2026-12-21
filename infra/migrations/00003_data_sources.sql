-- +goose Up
-- Phase 2: data connectivity and schema discovery
-- (docs/implementation_plan.md Phase 2; spec §3.A, §5.2–5.3, §7.2–7.3).
--
-- A tenant connects read-only data sources (a PostgreSQL database) or imports
-- files (CSV/Excel). Introspection records the discovered schema — tables,
-- columns, relationships, row counts, profiling, and data-quality flags — so
-- the catalog UI and later phases can reason about the data without re-reading
-- the source every time. Imported file rows live in dataset_rows so a file
-- becomes a queryable, tenant-scoped table.
--
-- Every table carries organization_id and is protected by the same Row-Level
-- Security model as Phase 1 (see 00002): a row is visible only to a member of
-- its organization acting in that organization. Source credentials are never
-- stored in clear text — only the envelope-encrypted blob the application
-- decrypts with its master key (internal/secrets).

-- --------------------------------------------------------------------------
-- Data sources
-- --------------------------------------------------------------------------

CREATE TABLE data_sources (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    kind             TEXT NOT NULL CHECK (kind IN ('postgres', 'file')),
    status           TEXT NOT NULL DEFAULT 'pending'
                         CHECK (status IN ('pending', 'connected', 'error')),

    -- Non-secret connection metadata, kept in clear for display and for
    -- rebuilding the DSN. The password (the only true secret) lives encrypted
    -- in `credentials`.
    host             TEXT NOT NULL DEFAULT '',
    port             INTEGER NOT NULL DEFAULT 0,
    database_name    TEXT NOT NULL DEFAULT '',
    db_username      TEXT NOT NULL DEFAULT '',
    ssl_mode         TEXT NOT NULL DEFAULT '',

    -- Envelope-encrypted secret blob (internal/secrets): NULL for file sources.
    credentials      BYTEA,

    last_error       TEXT NOT NULL DEFAULT '',
    last_tested_at   TIMESTAMPTZ,
    last_synced_at   TIMESTAMPTZ,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (organization_id, name)
);

CREATE INDEX data_sources_org_idx ON data_sources (organization_id, created_at DESC);

-- --------------------------------------------------------------------------
-- Datasets (a discovered table/view, or an imported file)
-- --------------------------------------------------------------------------

CREATE TABLE datasets (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    source_id        UUID NOT NULL REFERENCES data_sources (id) ON DELETE CASCADE,
    schema_name      TEXT NOT NULL DEFAULT '',
    table_name       TEXT NOT NULL,
    display_name     TEXT NOT NULL DEFAULT '',
    kind             TEXT NOT NULL DEFAULT 'table'
                         CHECK (kind IN ('table', 'view', 'file')),
    row_count        BIGINT,
    -- Summary data-quality signals for the dataset, e.g.
    -- {"flags":["no_primary_key"], "profiled_rows": 500}.
    quality          JSONB NOT NULL DEFAULT '{}',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (source_id, schema_name, table_name)
);

CREATE INDEX datasets_source_idx ON datasets (source_id);

CREATE TABLE dataset_columns (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id    UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    dataset_id         UUID NOT NULL REFERENCES datasets (id) ON DELETE CASCADE,
    ordinal            INTEGER NOT NULL,
    name               TEXT NOT NULL,
    -- Normalized logical type (text, integer, number, boolean, date,
    -- timestamp, json) plus the raw source/inferred type for transparency.
    data_type          TEXT NOT NULL,
    source_type        TEXT NOT NULL DEFAULT '',
    nullable           BOOLEAN NOT NULL DEFAULT TRUE,
    is_primary_key     BOOLEAN NOT NULL DEFAULT FALSE,
    references_dataset UUID REFERENCES datasets (id) ON DELETE SET NULL,
    references_column  TEXT NOT NULL DEFAULT '',

    -- Profiling (bounded sample for a Postgres source, full for a file import).
    null_count         BIGINT,
    distinct_count     BIGINT,
    sample_values      JSONB NOT NULL DEFAULT '[]',
    quality_flags      JSONB NOT NULL DEFAULT '[]',

    UNIQUE (dataset_id, name)
);

CREATE INDEX dataset_columns_dataset_idx ON dataset_columns (dataset_id, ordinal);

CREATE TABLE dataset_relationships (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    source_id        UUID NOT NULL REFERENCES data_sources (id) ON DELETE CASCADE,
    constraint_name  TEXT NOT NULL DEFAULT '',
    from_dataset     UUID NOT NULL REFERENCES datasets (id) ON DELETE CASCADE,
    from_column      TEXT NOT NULL,
    to_dataset       UUID NOT NULL REFERENCES datasets (id) ON DELETE CASCADE,
    to_column        TEXT NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX dataset_relationships_source_idx ON dataset_relationships (source_id);

-- Imported file rows. One row per source record, data stored as a JSON object
-- keyed by column name. This makes an imported file a queryable, tenant-scoped
-- dataset without granting the application DDL on the app database.
CREATE TABLE dataset_rows (
    id               BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    dataset_id       UUID NOT NULL REFERENCES datasets (id) ON DELETE CASCADE,
    row_index        INTEGER NOT NULL,
    data             JSONB NOT NULL
);

CREATE INDEX dataset_rows_dataset_idx ON dataset_rows (dataset_id, row_index);

-- --------------------------------------------------------------------------
-- Row-Level Security (same model as Phase 1: scoped to the active org)
-- --------------------------------------------------------------------------

-- A helper that expresses the common predicate: the row belongs to the active
-- organization and the caller is a member of it. Reused by every policy below.

ALTER TABLE data_sources ENABLE ROW LEVEL SECURITY;
ALTER TABLE data_sources FORCE ROW LEVEL SECURITY;
CREATE POLICY data_sources_select ON data_sources FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY data_sources_insert ON data_sources FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY data_sources_update ON data_sources FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY data_sources_delete ON data_sources FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE datasets ENABLE ROW LEVEL SECURITY;
ALTER TABLE datasets FORCE ROW LEVEL SECURITY;
CREATE POLICY datasets_select ON datasets FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY datasets_insert ON datasets FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY datasets_update ON datasets FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY datasets_delete ON datasets FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE dataset_columns ENABLE ROW LEVEL SECURITY;
ALTER TABLE dataset_columns FORCE ROW LEVEL SECURITY;
CREATE POLICY dataset_columns_select ON dataset_columns FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dataset_columns_insert ON dataset_columns FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dataset_columns_update ON dataset_columns FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dataset_columns_delete ON dataset_columns FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE dataset_relationships ENABLE ROW LEVEL SECURITY;
ALTER TABLE dataset_relationships FORCE ROW LEVEL SECURITY;
CREATE POLICY dataset_relationships_select ON dataset_relationships FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dataset_relationships_insert ON dataset_relationships FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dataset_relationships_delete ON dataset_relationships FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE dataset_rows ENABLE ROW LEVEL SECURITY;
ALTER TABLE dataset_rows FORCE ROW LEVEL SECURITY;
CREATE POLICY dataset_rows_select ON dataset_rows FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dataset_rows_insert ON dataset_rows FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dataset_rows_delete ON dataset_rows FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- +goose Down
DROP TABLE IF EXISTS dataset_rows;
DROP TABLE IF EXISTS dataset_relationships;
DROP TABLE IF EXISTS dataset_columns;
DROP TABLE IF EXISTS datasets;
DROP TABLE IF EXISTS data_sources;
