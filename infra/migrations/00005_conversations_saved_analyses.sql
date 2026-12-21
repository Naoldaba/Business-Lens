-- +goose Up
-- Phase 6: conversational exploration & saved analyses
-- (docs/implementation_plan.md Phase 6; spec §3.B, §3.H subset, §7.6).
--
-- An analytical conversation is a persistent thread of turns. Each turn records
-- the natural-language question and the full evidence-first answer envelope the
-- analyst produced (status, SQL, columns, a bounded row sample, metrics used,
-- assumptions, and the Phase 5 evidence). Persisting the turn lets a follow-up
-- inherit prior context (the previous question + governed SQL) and lets a
-- conversation reopen exactly as it was.
--
-- A saved analysis is a named snapshot of one answer — its question, working SQL,
-- result, and evidence — so a user can revisit it later (spec §7.6). The snapshot
-- keeps the SQL so a technical user can re-run it against fresh data.
--
-- Both carry organization_id and are protected by the same Row-Level Security
-- model as Phases 1–3 (see 00002/00003/00004): a row is visible only to a member
-- of its organization acting in that organization. The stored result holds a
-- bounded sample of the tenant's own business rows — the same tenant-scoped,
-- RLS-protected data already materialized for the catalog — never another
-- tenant's.

-- --------------------------------------------------------------------------
-- Conversations + their turns
-- --------------------------------------------------------------------------

CREATE TABLE conversations (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    -- The data source the conversation is exploring. SET NULL (not CASCADE) so a
    -- conversation's history survives the source being removed.
    source_id        UUID REFERENCES data_sources (id) ON DELETE SET NULL,
    title            TEXT NOT NULL DEFAULT '',
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX conversations_org_idx ON conversations (organization_id, updated_at DESC);

CREATE TABLE conversation_turns (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    conversation_id  UUID NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,
    -- 1-based position within the conversation.
    seq              INTEGER NOT NULL,
    question         TEXT NOT NULL DEFAULT '',
    -- The full answer envelope the analyst returned for this turn: status, title,
    -- explanation, sql, columns, a bounded row sample, metrics_used, assumptions,
    -- chart_type, and the Phase 5 evidence. Governed, read-only, and tenant-scoped.
    result           JSONB NOT NULL DEFAULT '{}',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (conversation_id, seq)
);

CREATE INDEX conversation_turns_idx ON conversation_turns (conversation_id, seq);

-- --------------------------------------------------------------------------
-- Saved analyses (named, reopenable snapshots)
-- --------------------------------------------------------------------------

CREATE TABLE saved_analyses (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    source_id        UUID REFERENCES data_sources (id) ON DELETE SET NULL,
    name             TEXT NOT NULL,
    question         TEXT NOT NULL DEFAULT '',
    -- The answer envelope snapshot (same shape as conversation_turns.result): the
    -- SQL, result sample, and evidence, so the analysis reopens intact (spec §7.6).
    result           JSONB NOT NULL DEFAULT '{}',
    created_by       UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX saved_analyses_org_idx ON saved_analyses (organization_id, created_at DESC);

-- --------------------------------------------------------------------------
-- Row-Level Security (same model as Phases 1–3: scoped to the active org)
-- --------------------------------------------------------------------------

ALTER TABLE conversations ENABLE ROW LEVEL SECURITY;
ALTER TABLE conversations FORCE ROW LEVEL SECURITY;
CREATE POLICY conversations_select ON conversations FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY conversations_insert ON conversations FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY conversations_update ON conversations FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY conversations_delete ON conversations FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE conversation_turns ENABLE ROW LEVEL SECURITY;
ALTER TABLE conversation_turns FORCE ROW LEVEL SECURITY;
-- Turns are append-only from the application's perspective (a conversation grows
-- by adding rows); no UPDATE policy is granted.
CREATE POLICY conversation_turns_select ON conversation_turns FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY conversation_turns_insert ON conversation_turns FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY conversation_turns_delete ON conversation_turns FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

ALTER TABLE saved_analyses ENABLE ROW LEVEL SECURITY;
ALTER TABLE saved_analyses FORCE ROW LEVEL SECURITY;
CREATE POLICY saved_analyses_select ON saved_analyses FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY saved_analyses_insert ON saved_analyses FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY saved_analyses_update ON saved_analyses FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY saved_analyses_delete ON saved_analyses FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- +goose Down
DROP TABLE IF EXISTS saved_analyses;
DROP TABLE IF EXISTS conversation_turns;
DROP TABLE IF EXISTS conversations;
