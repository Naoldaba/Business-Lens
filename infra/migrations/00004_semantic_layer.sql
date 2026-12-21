-- +goose Up
-- Phase 3: semantic layer & governed metrics
-- (docs/implementation_plan.md Phase 3; spec §3.D, §6, §7.3).
--
-- A tenant's KPIs live here once and resolve identically everywhere — the
-- analyst, dashboards, and reports all read the same governed definition
-- (spec §10: one meaning per metric). A metric definition is versioned: editing
-- it writes a new immutable version and bumps the metric's pointer, so changes
-- are auditable and reversible and prior versions stay inspectable (spec §9).
--
-- Synonyms route natural-language phrases ("sales", "revenue") to an approved
-- metric or dimension, so NL→SQL (Phase 4) resolves terms to governed meanings
-- rather than guessing. The glossary captures business terms for shared
-- understanding.
--
-- Every table carries organization_id and is protected by the same Row-Level
-- Security model as Phases 1–2 (see 00002/00003): a row is visible only to a
-- member of its organization acting in that organization.

-- --------------------------------------------------------------------------
-- Metrics (the governed KPI) + immutable version history
-- --------------------------------------------------------------------------

CREATE TABLE metrics (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    -- Stable machine key shown in the UI (monospace), e.g. "net_return_rate".
    metric_key       TEXT NOT NULL,
    display_name     TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    -- draft: proposed, not yet governed. published: the approved definition
    -- other surfaces resolve against. archived: retired, kept for lineage.
    status           TEXT NOT NULL DEFAULT 'draft'
                         CHECK (status IN ('draft', 'published', 'archived')),
    -- The base dataset the metric is computed from (Phase 2 catalog).
    dataset_id       UUID REFERENCES datasets (id) ON DELETE SET NULL,
    owner_user_id    UUID REFERENCES users (id) ON DELETE SET NULL,
    -- Points at the metric_versions row that is live for this metric.
    current_version  INTEGER NOT NULL DEFAULT 1,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (organization_id, metric_key)
);

CREATE INDEX metrics_org_idx ON metrics (organization_id, created_at DESC);
CREATE INDEX metrics_dataset_idx ON metrics (dataset_id);

CREATE TABLE metric_versions (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    metric_id        UUID NOT NULL REFERENCES metrics (id) ON DELETE CASCADE,
    version          INTEGER NOT NULL,
    -- The metric definition language (aggregation, measure, filters, grain,
    -- period-comparison semantics) as a governed JSON document. The Go semantic
    -- engine (internal/semantic) compiles this to read-only SQL identically for
    -- every surface.
    definition       JSONB NOT NULL,
    change_note      TEXT NOT NULL DEFAULT '',
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (metric_id, version)
);

CREATE INDEX metric_versions_metric_idx ON metric_versions (metric_id, version DESC);

-- --------------------------------------------------------------------------
-- Dimensions (governed grouping attributes) and calculated fields
-- --------------------------------------------------------------------------

CREATE TABLE dimensions (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    dimension_key    TEXT NOT NULL,
    display_name     TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    dataset_id       UUID REFERENCES datasets (id) ON DELETE SET NULL,
    column_name      TEXT NOT NULL DEFAULT '',
    data_type        TEXT NOT NULL DEFAULT 'text',
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (organization_id, dimension_key)
);

CREATE INDEX dimensions_org_idx ON dimensions (organization_id);

-- A reusable named expression (e.g. margin = revenue - cost) that metrics and
-- dimensions can reference. The expression is a governed, read-only SQL snippet
-- over the base dataset's columns.
CREATE TABLE calculated_fields (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    field_key        TEXT NOT NULL,
    display_name     TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    dataset_id       UUID REFERENCES datasets (id) ON DELETE SET NULL,
    expression       TEXT NOT NULL,
    data_type        TEXT NOT NULL DEFAULT 'number',
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (organization_id, field_key)
);

CREATE INDEX calculated_fields_org_idx ON calculated_fields (organization_id);

-- --------------------------------------------------------------------------
-- Glossary terms and synonyms
-- --------------------------------------------------------------------------

CREATE TABLE glossary_terms (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    term             TEXT NOT NULL,
    definition       TEXT NOT NULL DEFAULT '',
    -- Optional link to a governed metric this term describes.
    metric_id        UUID REFERENCES metrics (id) ON DELETE SET NULL,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (organization_id, term)
);

CREATE INDEX glossary_terms_org_idx ON glossary_terms (organization_id);

-- Maps a natural-language phrase to a governed metric or dimension, so Phase 4
-- NL→SQL resolves "sales"/"revenue" to the one approved definition.
CREATE TABLE synonyms (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    phrase           TEXT NOT NULL,
    target_type      TEXT NOT NULL CHECK (target_type IN ('metric', 'dimension')),
    target_id        UUID NOT NULL,
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- One phrase resolves to one meaning within a tenant.
    UNIQUE (organization_id, phrase)
);

CREATE INDEX synonyms_org_idx ON synonyms (organization_id);
CREATE INDEX synonyms_target_idx ON synonyms (target_type, target_id);

-- --------------------------------------------------------------------------
-- Row-Level Security (same model as Phases 1–2: scoped to the active org)
-- --------------------------------------------------------------------------

ALTER TABLE metrics ENABLE ROW LEVEL SECURITY;
ALTER TABLE metrics FORCE ROW LEVEL SECURITY;
CREATE POLICY metrics_select ON metrics FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY metrics_insert ON metrics FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY metrics_update ON metrics FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY metrics_delete ON metrics FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE metric_versions ENABLE ROW LEVEL SECURITY;
ALTER TABLE metric_versions FORCE ROW LEVEL SECURITY;
-- Versions are append-only from the application's perspective (a new edit is a
-- new row); no UPDATE/DELETE policy is granted, so history cannot be rewritten.
CREATE POLICY metric_versions_select ON metric_versions FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY metric_versions_insert ON metric_versions FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE dimensions ENABLE ROW LEVEL SECURITY;
ALTER TABLE dimensions FORCE ROW LEVEL SECURITY;
CREATE POLICY dimensions_select ON dimensions FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dimensions_insert ON dimensions FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dimensions_update ON dimensions FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dimensions_delete ON dimensions FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE calculated_fields ENABLE ROW LEVEL SECURITY;
ALTER TABLE calculated_fields FORCE ROW LEVEL SECURITY;
CREATE POLICY calculated_fields_select ON calculated_fields FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY calculated_fields_insert ON calculated_fields FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY calculated_fields_update ON calculated_fields FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY calculated_fields_delete ON calculated_fields FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE glossary_terms ENABLE ROW LEVEL SECURITY;
ALTER TABLE glossary_terms FORCE ROW LEVEL SECURITY;
CREATE POLICY glossary_terms_select ON glossary_terms FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY glossary_terms_insert ON glossary_terms FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY glossary_terms_update ON glossary_terms FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY glossary_terms_delete ON glossary_terms FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE synonyms ENABLE ROW LEVEL SECURITY;
ALTER TABLE synonyms FORCE ROW LEVEL SECURITY;
CREATE POLICY synonyms_select ON synonyms FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY synonyms_insert ON synonyms FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY synonyms_delete ON synonyms FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- +goose Down
DROP TABLE IF EXISTS synonyms;
DROP TABLE IF EXISTS glossary_terms;
DROP TABLE IF EXISTS calculated_fields;
DROP TABLE IF EXISTS dimensions;
DROP TABLE IF EXISTS metric_versions;
DROP TABLE IF EXISTS metrics;
