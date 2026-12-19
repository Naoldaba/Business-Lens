-- Phase 0 development seed.
-- Intentionally minimal: records that the seed ran. Phase 1 replaces this with
-- a demo organization, an admin user, and sample roles.

INSERT INTO schema_metadata (key, value)
VALUES ('seeded', 'true')
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now();
