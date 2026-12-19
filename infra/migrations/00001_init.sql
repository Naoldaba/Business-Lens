-- +goose Up
-- Phase 0 baseline: a schema_metadata marker table only. The real tenancy,
-- auth, RBAC, and audit tables arrive in Phase 1 (see docs/implementation_plan.md).
-- This migration exists so the migration tooling, CI, and dev seed have a
-- verifiable first step.

CREATE TABLE IF NOT EXISTS schema_metadata (
    key         TEXT PRIMARY KEY,
    value       TEXT NOT NULL,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO schema_metadata (key, value)
VALUES ('bootstrap_phase', '0')
ON CONFLICT (key) DO NOTHING;

-- +goose Down
DROP TABLE IF EXISTS schema_metadata;
