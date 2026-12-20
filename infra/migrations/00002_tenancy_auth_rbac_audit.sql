-- +goose Up
-- Phase 1: tenancy, authentication, RBAC, and a tamper-evident audit log
-- (docs/implementation_plan.md Phase 1; spec §4, §7.1).
--
-- Tenancy model: a global `users` identity can belong to many `organizations`
-- through `memberships`, each carrying a role. Every tenant-owned row carries
-- `organization_id`. The application is the authoritative enforcer of tenant
-- scoping (every query derives organization_id from the authenticated session,
-- never from client input); Row-Level Security below is defense-in-depth.

-- --------------------------------------------------------------------------
-- Core identity & tenancy tables
-- --------------------------------------------------------------------------

CREATE TABLE organizations (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name        TEXT NOT NULL,
    slug        TEXT NOT NULL UNIQUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE users (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email         TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    name          TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Email is a case-insensitive unique identity.
CREATE UNIQUE INDEX users_email_lower_key ON users (lower(email));

CREATE TABLE memberships (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id         UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role            TEXT NOT NULL CHECK (role IN ('admin', 'analyst', 'viewer')),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (organization_id, user_id)
);

CREATE INDEX memberships_user_idx ON memberships (user_id);

CREATE TABLE invitations (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    email           TEXT NOT NULL,
    role            TEXT NOT NULL CHECK (role IN ('admin', 'analyst', 'viewer')),
    token_hash      TEXT NOT NULL UNIQUE,
    status          TEXT NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending', 'accepted', 'revoked', 'expired')),
    invited_by      UUID REFERENCES users (id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at      TIMESTAMPTZ NOT NULL,
    accepted_at     TIMESTAMPTZ
);

CREATE INDEX invitations_org_idx ON invitations (organization_id);

-- Opaque, revocable sessions. We store only a SHA-256 hash of the token, never
-- the token itself. The active organization lives on the session so that role
-- and membership are re-read from the database on every request — a role
-- change therefore takes effect immediately (Phase 1 acceptance criterion).
CREATE TABLE sessions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    organization_id UUID REFERENCES organizations (id) ON DELETE SET NULL,
    token_hash      TEXT NOT NULL UNIQUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at      TIMESTAMPTZ NOT NULL,
    revoked_at      TIMESTAMPTZ,
    user_agent      TEXT NOT NULL DEFAULT '',
    ip              TEXT NOT NULL DEFAULT ''
);

CREATE INDEX sessions_user_idx ON sessions (user_id);

-- Append-only audit log (spec §4, §10). Privileged actions write here in the
-- same transaction as the action itself. Updates and deletes are blocked by a
-- trigger below so the log is tamper-evident.
CREATE TABLE audit_log (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    organization_id UUID REFERENCES organizations (id) ON DELETE SET NULL,
    actor_user_id   UUID REFERENCES users (id) ON DELETE SET NULL,
    action          TEXT NOT NULL,
    resource_type   TEXT NOT NULL DEFAULT '',
    resource_id     TEXT NOT NULL DEFAULT '',
    correlation_id  TEXT NOT NULL DEFAULT '',
    ip              TEXT NOT NULL DEFAULT '',
    user_agent      TEXT NOT NULL DEFAULT '',
    metadata        JSONB NOT NULL DEFAULT '{}',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX audit_log_org_created_idx ON audit_log (organization_id, created_at DESC);

-- --------------------------------------------------------------------------
-- Append-only guard for the audit log
-- --------------------------------------------------------------------------

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION audit_log_no_mutate() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit_log is append-only: % is not permitted', TG_OP;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER audit_log_no_update_delete
    BEFORE UPDATE OR DELETE OR TRUNCATE ON audit_log
    FOR EACH STATEMENT EXECUTE FUNCTION audit_log_no_mutate();

-- --------------------------------------------------------------------------
-- Row-Level Security (defense-in-depth)
-- --------------------------------------------------------------------------
-- The application sets two per-transaction GUCs via set_config():
--   app.current_org   active organization id (the tenant)
--   app.current_user  authenticated user id
-- app.bypass_rls = 'on' is used only by narrowly-scoped, secret-keyed pre-auth
-- lookups (accepting an invitation by its token). FORCE ROW LEVEL SECURITY
-- makes these policies apply even to the table owner the app connects as.

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app_current_org() RETURNS uuid
LANGUAGE sql STABLE AS $$
    SELECT nullif(current_setting('app.current_org', true), '')::uuid
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app_current_user() RETURNS uuid
LANGUAGE sql STABLE AS $$
    SELECT nullif(current_setting('app.current_user', true), '')::uuid
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app_bypass_rls() RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT coalesce(current_setting('app.bypass_rls', true), '') = 'on'
$$;
-- +goose StatementEnd

-- app_is_member checks that the authenticated user belongs to the given org.
-- It is SECURITY DEFINER so that, when invoked from a policy, its own read of
-- memberships does not re-trigger that policy (which would either recurse or
-- hide the very row it needs). This is what makes isolation hold even if the
-- application sets app.current_org to an organization the user does not belong
-- to: reads still require a real membership.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app_is_member(org uuid) RETURNS boolean
LANGUAGE sql SECURITY DEFINER STABLE AS $$
    SELECT EXISTS (
        SELECT 1 FROM memberships m
        WHERE m.organization_id = org AND m.user_id = app_current_user()
    )
$$;
-- +goose StatementEnd

-- memberships: readable within an org only by a member of that org, OR your own
-- membership rows (so a user can discover their orgs at login). You may insert
-- your OWN membership (signup / invitation accept bootstrap the first member),
-- but changing or removing others requires membership in the org.
ALTER TABLE memberships ENABLE ROW LEVEL SECURITY;
ALTER TABLE memberships FORCE ROW LEVEL SECURITY;

CREATE POLICY memberships_select ON memberships FOR SELECT
    USING (
        (organization_id = app_current_org() AND app_is_member(app_current_org()))
        OR user_id = app_current_user()
    );
CREATE POLICY memberships_insert ON memberships FOR INSERT
    WITH CHECK (
        organization_id = app_current_org()
        AND (app_is_member(app_current_org()) OR user_id = app_current_user())
    );
CREATE POLICY memberships_update ON memberships FOR UPDATE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()))
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY memberships_delete ON memberships FOR DELETE
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));

-- invitations: confined to members of the active org, except the secret-token
-- accept path, which runs with bypass before membership exists.
ALTER TABLE invitations ENABLE ROW LEVEL SECURITY;
ALTER TABLE invitations FORCE ROW LEVEL SECURITY;

CREATE POLICY invitations_select ON invitations FOR SELECT
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());
CREATE POLICY invitations_insert ON invitations FOR INSERT
    WITH CHECK (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY invitations_update ON invitations FOR UPDATE
    USING ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls())
    WITH CHECK ((organization_id = app_current_org() AND app_is_member(app_current_org())) OR app_bypass_rls());

-- audit_log: readable only by members of the active org; inserts must match the
-- active org (or be org-less pre-auth events, or the bootstrapping signup tx).
-- Update/delete have no policy and are further blocked by the append-only
-- trigger.
ALTER TABLE audit_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_log FORCE ROW LEVEL SECURITY;

CREATE POLICY audit_log_select ON audit_log FOR SELECT
    USING (organization_id = app_current_org() AND app_is_member(app_current_org()));
CREATE POLICY audit_log_insert ON audit_log FOR INSERT
    WITH CHECK (
        organization_id = app_current_org()
        OR organization_id IS NULL
        OR app_bypass_rls()
    );

-- organizations: an org row is visible only to its members. Signup inserts the
-- row under its own id (app.current_org is set to the new org for that tx), so
-- the bootstrap insert is permitted before the first membership exists.
-- (users carries no RLS: identities are global and must be findable by email
-- before any org context exists, e.g. at login.)
ALTER TABLE organizations ENABLE ROW LEVEL SECURITY;
ALTER TABLE organizations FORCE ROW LEVEL SECURITY;

CREATE POLICY organizations_select ON organizations FOR SELECT
    USING (app_is_member(id));
CREATE POLICY organizations_insert ON organizations FOR INSERT
    WITH CHECK (id = app_current_org());
CREATE POLICY organizations_update ON organizations FOR UPDATE
    USING (app_is_member(id))
    WITH CHECK (app_is_member(id));

-- +goose Down
DROP TABLE IF EXISTS audit_log;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS invitations;
DROP TABLE IF EXISTS memberships;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS organizations;
DROP FUNCTION IF EXISTS audit_log_no_mutate();
DROP FUNCTION IF EXISTS app_is_member(uuid);
DROP FUNCTION IF EXISTS app_current_org();
DROP FUNCTION IF EXISTS app_current_user();
DROP FUNCTION IF EXISTS app_bypass_rls();
