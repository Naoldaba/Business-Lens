# Database migrations

SQL migrations for the application (metadata) database. Files are ordered by
their numeric prefix and use `goose`'s `-- +goose Up` / `-- +goose Down`
annotations (dollar-quoted bodies are wrapped in `-- +goose StatementBegin/End`).

## Running

Two ways, both reading `DATABASE_URL` from the environment and both compatible
with the same files:

```bash
# Bundled runner (what the dev stack's `migrate` service uses). Applies every
# pending Up section in order, tracked in schema_migrations; idempotent.
go run ./cmd/migrate

# Or the goose CLI, for up/down/status by hand:
goose -dir infra/migrations postgres "$DATABASE_URL" up
goose -dir infra/migrations postgres "$DATABASE_URL" down
goose -dir infra/migrations postgres "$DATABASE_URL" status
```

The dev stack runs the bundled runner automatically via the `migrate` service
in `infra/docker-compose.yml` before the API starts.

## Conventions

- One logical change per migration; never edit a migration that has shipped.
- Every `Up` has a matching `Down`.
- Keep tenant scoping (`organization_id`) on every tenant-owned table, and add a
  Row-Level Security policy for it (see `00002` for the pattern: policies key off
  `app_current_org()` / `app_current_user()` set per transaction by the store,
  and `app_is_member()` enforces that the caller belongs to the active org).
- The API must connect as a **non-superuser, non-`BYPASSRLS`** role (`bl_app` in
  dev, created by `infra/init`) or RLS is bypassed. Migrations and the seed run
  as the owner.

Phase 1 added `organizations`, `users`, `memberships`, `invitations`,
`sessions`, and the append-only `audit_log`.
