-- +goose Up
-- Phase 15: transactional outbox email service & account-lifecycle emails
-- (docs/implementation_plan.md Phase 15; spec §4, §9).
--
-- The outbox pattern guarantees an email is enqueued in the SAME transaction as
-- the domain write that causes it (an invitation, a reset-token, a verification
-- token). The row therefore commits atomically with its cause: no email for a
-- rolled-back action, and no lost email for a committed one. A background
-- drainer claims pending rows with FOR UPDATE SKIP LOCKED, sends them, and marks
-- each sent/failed with bounded retries.
--
-- email_outbox and auth_tokens are backend-only auth/infrastructure, reached
-- solely by the Go backend — never by a tenant-facing query. Like the `sessions`
-- table (00002) they carry NO Row-Level Security: the secret token or the server
-- process is the authorization. email_outbox keeps organization_id for context
-- and cascade cleanup, but it is not a tenant-scoped read surface.

CREATE TABLE email_outbox (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Nullable: password-reset and verification emails are addressed to a global
    -- user identity, not an organization.
    organization_id UUID REFERENCES organizations (id) ON DELETE CASCADE,
    to_email        TEXT NOT NULL,
    template        TEXT NOT NULL
                       CHECK (template IN ('invitation', 'password_reset', 'email_verification')),
    subject         TEXT NOT NULL,
    -- Template variables (name, link, org_name, role, expires_at). Rendered by
    -- internal/email; stored as data so the drainer is stateless.
    payload         JSONB NOT NULL DEFAULT '{}',
    status          TEXT NOT NULL DEFAULT 'pending'
                       CHECK (status IN ('pending', 'sent', 'failed')),
    attempts        INT NOT NULL DEFAULT 0,
    last_error      TEXT NOT NULL DEFAULT '',
    -- When the drainer may next attempt this row (exponential backoff on failure).
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    sent_at         TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The drainer scans for pending rows that are due, oldest first.
CREATE INDEX email_outbox_due_idx ON email_outbox (status, next_attempt_at);

-- Single-use, time-boxed secret tokens for pre-auth account flows. Only the
-- SHA-256 hash is stored (the plaintext is mailed once), exactly like sessions
-- and invitations. email is captured so the drainer/flow does not need to
-- re-read the user after the token is consumed.
CREATE TABLE auth_tokens (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    purpose     TEXT NOT NULL
                   CHECK (purpose IN ('password_reset', 'email_verification')),
    token_hash  TEXT NOT NULL UNIQUE,
    email       TEXT NOT NULL,
    expires_at  TIMESTAMPTZ NOT NULL,
    used_at     TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX auth_tokens_user_idx ON auth_tokens (user_id, purpose);

-- Whether the user has confirmed ownership of their email address.
ALTER TABLE users ADD COLUMN email_verified_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE users DROP COLUMN email_verified_at;
DROP TABLE IF EXISTS auth_tokens;
DROP TABLE IF EXISTS email_outbox;
