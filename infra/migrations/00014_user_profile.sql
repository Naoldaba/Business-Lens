-- +goose Up
-- Profile management: personal details, avatar, and password metadata on the
-- global users identity (docs/figma/profile.png).
--
-- Avatars are stored in the provider-agnostic object store when it is configured
-- (avatar_key -> internal/objectstore), and fall back to a bytea blob in the DB
-- otherwise, so the feature works with zero infrastructure in dev. Only one of
-- the two is ever populated for a user.
ALTER TABLE users
    ADD COLUMN job_title           TEXT        NOT NULL DEFAULT '',
    ADD COLUMN timezone            TEXT        NOT NULL DEFAULT '',
    ADD COLUMN avatar_key          TEXT        NOT NULL DEFAULT '',
    ADD COLUMN avatar_data         BYTEA,
    ADD COLUMN avatar_content_type TEXT        NOT NULL DEFAULT '',
    ADD COLUMN avatar_updated_at   TIMESTAMPTZ,
    ADD COLUMN password_changed_at TIMESTAMPTZ NOT NULL DEFAULT now();

-- +goose Down
ALTER TABLE users
    DROP COLUMN job_title,
    DROP COLUMN timezone,
    DROP COLUMN avatar_key,
    DROP COLUMN avatar_data,
    DROP COLUMN avatar_content_type,
    DROP COLUMN avatar_updated_at,
    DROP COLUMN password_changed_at;
