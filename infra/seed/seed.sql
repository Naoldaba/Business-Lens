-- Phase 1 development seed. Run as the database owner (superuser), after
-- migrations, e.g.:
--   psql "$DATABASE_URL" -f infra/seed/seed.sql
-- The owner bypasses Row-Level Security, so these inserts are not org-scoped.
--
-- Creates a demo organization with one admin user:
--   email:    admin@demo.test
--   password: demo12345        (bcrypt hash below; dev only — never reuse)
-- Idempotent: safe to run repeatedly.

INSERT INTO organizations (id, name, slug)
VALUES ('00000000-0000-0000-0000-0000000000a1', 'Demo Organization', 'demo')
ON CONFLICT DO NOTHING;

INSERT INTO users (id, email, password_hash, name)
VALUES (
    '00000000-0000-0000-0000-0000000000b1',
    'admin@demo.test',
    '$2a$10$CkwziR5VLRyqA.LRgQ.aEO3VjXAKXnnsIotGjwIcnSO77mpgJI5eG',
    'Demo Admin'
)
ON CONFLICT DO NOTHING;

INSERT INTO memberships (organization_id, user_id, role)
VALUES (
    '00000000-0000-0000-0000-0000000000a1',
    '00000000-0000-0000-0000-0000000000b1',
    'admin'
)
ON CONFLICT DO NOTHING;
