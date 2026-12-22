-- +goose Up
-- Phase 7: dashboards (create & share)
-- (docs/implementation_plan.md Phase 7; spec §3.C, §7.7).
--
-- A dashboard assembles tiles — saved analyses or governed-metric queries — into
-- a board that can be shared within the organization. Every tile references a
-- governed object (a saved analysis snapshot or a metric), so a board never
-- hand-writes a metric's formula: it resolves through the same semantic layer as
-- the analyst (spec §10, "one meaning per metric"). Sharing is tenant-scoped: an
-- 'org' board is visible to every member of the organization, a 'private' board
-- only to its creator. The data a tile shows is still produced in the Go plane
-- under the viewer's tenant scope, so sharing a board never exposes data a
-- recipient's organization cannot already see (spec §4, §7.7 acceptance).
--
-- Both tables carry organization_id and are protected by the same Row-Level
-- Security model as Phases 1–6 (see 00002–00005): a row is visible only to a
-- member of its organization acting in that organization.

-- --------------------------------------------------------------------------
-- Dashboards
-- --------------------------------------------------------------------------

CREATE TABLE dashboards (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    -- 'private' (only the creator) or 'org' (shared with every org member).
    visibility       TEXT NOT NULL DEFAULT 'private'
                       CHECK (visibility IN ('private', 'org')),
    -- Dashboard-level filters (e.g. a time range label and selected segments).
    -- Presentation-only hints; tiles still resolve through the semantic layer.
    filters          JSONB NOT NULL DEFAULT '{}',
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX dashboards_org_idx ON dashboards (organization_id, updated_at DESC);

CREATE TABLE dashboard_tiles (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    dashboard_id     UUID NOT NULL REFERENCES dashboards (id) ON DELETE CASCADE,
    -- 1-based order within the board (left-to-right, top-to-bottom reading order).
    seq              INTEGER NOT NULL,
    -- kpi | chart | table resolve a metric live; analysis renders a saved
    -- analysis snapshot; summary pins the latest AI weekly summary (Phase 8).
    tile_type        TEXT NOT NULL
                       CHECK (tile_type IN ('kpi', 'chart', 'table', 'analysis', 'summary')),
    title            TEXT NOT NULL DEFAULT '',
    subtitle         TEXT NOT NULL DEFAULT '',
    -- Grid span: a third, a half, or the full row width.
    width            TEXT NOT NULL DEFAULT 'third'
                       CHECK (width IN ('third', 'half', 'full')),
    -- The governed object this tile renders. Exactly one is set for metric/analysis
    -- tiles; SET NULL (not CASCADE) so the board survives the object being removed,
    -- and the tile then renders an "unavailable" state rather than inventing data.
    metric_id        UUID REFERENCES metrics (id) ON DELETE SET NULL,
    analysis_id      UUID REFERENCES saved_analyses (id) ON DELETE SET NULL,
    -- Resolution hints for a metric tile: time grain (chart), group-by dimension
    -- (table/bar), chart_type override, and format. Governed, never SQL.
    config           JSONB NOT NULL DEFAULT '{}',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (dashboard_id, seq)
);

CREATE INDEX dashboard_tiles_idx ON dashboard_tiles (dashboard_id, seq);

-- --------------------------------------------------------------------------
-- Row-Level Security
-- --------------------------------------------------------------------------

ALTER TABLE dashboards ENABLE ROW LEVEL SECURITY;
ALTER TABLE dashboards FORCE ROW LEVEL SECURITY;
-- A member sees a board when it is shared with the org, or it is their own draft.
CREATE POLICY dashboards_select ON dashboards FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org())
           AND (visibility = 'org' OR created_by = app_current_user()));
CREATE POLICY dashboards_insert ON dashboards FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dashboards_update ON dashboards FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dashboards_delete ON dashboards FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE dashboard_tiles ENABLE ROW LEVEL SECURITY;
ALTER TABLE dashboard_tiles FORCE ROW LEVEL SECURITY;
-- A tile is visible only when its parent board is (same org + visibility rule).
CREATE POLICY dashboard_tiles_select ON dashboard_tiles FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org())
           AND EXISTS (SELECT 1 FROM dashboards d
                       WHERE d.id = dashboard_id
                         AND (d.visibility = 'org' OR d.created_by = app_current_user())));
CREATE POLICY dashboard_tiles_insert ON dashboard_tiles FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dashboard_tiles_update ON dashboard_tiles FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY dashboard_tiles_delete ON dashboard_tiles FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- +goose Down
DROP TABLE IF EXISTS dashboard_tiles;
DROP TABLE IF EXISTS dashboards;
