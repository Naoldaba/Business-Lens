# Database migrations

SQL migrations for the application (metadata) database, managed with
[`goose`](https://github.com/pressly/goose). Files are ordered by their numeric
prefix and use goose's `-- +goose Up` / `-- +goose Down` annotations.

## Running

Install goose, then (reading `DATABASE_URL` from your environment):

```bash
# apply all pending migrations
goose -dir infra/migrations postgres "$DATABASE_URL" up

# roll back the most recent
goose -dir infra/migrations postgres "$DATABASE_URL" down

# show status
goose -dir infra/migrations postgres "$DATABASE_URL" status
```

The dev stack can also run migrations automatically via the `migrate` service
in `infra/docker-compose.yml`.

## Conventions

- One logical change per migration; never edit a migration that has shipped.
- Every `Up` has a matching `Down`.
- Phase 1 adds `organizations`, `users`, `memberships`, `roles`, and the
  append-only `audit_log`. Keep tenant scoping (`organization_id`) on every
  tenant-owned table.
