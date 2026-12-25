-- +goose Up
-- Organization settings: branding (logo + accent color) and org-wide defaults
-- (timezone, fiscal-year start, currency). These make the Organization page a
-- real tenant-settings surface instead of a name-only card.
--
-- The logo mirrors the user-avatar storage model (00014): it lives in the
-- object store when one is configured (logo_key) and falls back to a bytea blob
-- otherwise, so the feature needs no infrastructure in dev. Only one is ever set.

ALTER TABLE organizations
    ADD COLUMN logo_key               TEXT     NOT NULL DEFAULT '',
    ADD COLUMN logo_data               BYTEA,
    ADD COLUMN logo_content_type       TEXT     NOT NULL DEFAULT '',
    ADD COLUMN logo_updated_at         TIMESTAMPTZ,
    -- Brand accent as a #rrggbb hex string; '' means "use the product default".
    ADD COLUMN accent_color            TEXT     NOT NULL DEFAULT '',
    -- Org-wide defaults for formatting metrics/forecasts/reports consistently.
    ADD COLUMN timezone                TEXT     NOT NULL DEFAULT '',
    ADD COLUMN fiscal_year_start_month SMALLINT NOT NULL DEFAULT 1
                                        CHECK (fiscal_year_start_month BETWEEN 1 AND 12),
    -- ISO 4217 currency code (e.g. USD); '' means unset.
    ADD COLUMN currency                TEXT     NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE organizations
    DROP COLUMN logo_key,
    DROP COLUMN logo_data,
    DROP COLUMN logo_content_type,
    DROP COLUMN logo_updated_at,
    DROP COLUMN accent_color,
    DROP COLUMN timezone,
    DROP COLUMN fiscal_year_start_month,
    DROP COLUMN currency;
