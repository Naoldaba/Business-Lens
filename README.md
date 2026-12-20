# Business Lens

An AI-powered business intelligence platform: connect your data, ask questions
in natural language, and get explainable, evidence-backed answers, dashboards,
insights, forecasts, reports, and approval-gated actions.

- **Product spec:** [`docs/ai_business_intelligence_product_spec.md`](docs/ai_business_intelligence_product_spec.md)
- **Implementation plan:** [`docs/implementation_plan.md`](docs/implementation_plan.md)
- **Working guidance for AI agents:** [`CLAUDE.md`](CLAUDE.md)

## Architecture (polyglot)

| Service | Path | Stack | Owns |
|---|---|---|---|
| Core backend | `apps/api` | Go | Connectors, read-only query execution, SQL safety gate, tenancy, RBAC, audit, workers. |
| AI service | `apps/ai` | Python / gRPC | LLM orchestration, NL→SQL, forecasting, anomaly detection, evals. |
| Frontend | `apps/web` | Next.js / TypeScript | UI: analyst, dashboards, catalog, metrics, reports, alerts, agents, admin. |

The two backends communicate over **gRPC** — the contract lives in
[`proto/`](proto/README.md) (generated stubs are committed). Business data stays
in the Go plane.

## Current status

**Phase 1 — Tenancy, authentication, RBAC & audit.** The security substrate every
later feature sits on:

- **Organizations, users, memberships, invitations, sessions** with tenant
  scoping on every row.
- **Authentication:** sign-up (bootstraps an org + first admin), login, logout,
  and opaque, revocable, database-backed sessions.
- **RBAC + ABAC:** Admin / Analyst / Viewer roles with a governed permission
  matrix in code, enforced as middleware. Roles are re-read per request, so a
  role change takes effect immediately.
- **Multi-tenant isolation** enforced at the query layer *and* by PostgreSQL
  Row-Level Security — the API connects as a least-privilege, non-superuser role
  so RLS genuinely bites (verified by integration tests).
- **Append-only audit log** of privileged actions, written in the same
  transaction as the action and protected by a tamper-evident trigger.
- **Admin area** (web): members, invitations, roles, organization settings, and
  the audit log.

Phase 0 (foundation: both services, health/readiness, structured logging +
correlation ids, the provider-abstracted Claude client with stub mode, the
cross-service smoke call, dev `docker-compose`, and CI) remains in place. See
the plan for what each later phase adds.

## Quick start

### Prerequisites
Go 1.22+, Python 3.11+ with [uv](https://docs.astral.sh/uv/), Node 22+, Docker.

### 1. Configure
```bash
cp .env.example .env            # fill in values; leave ANTHROPIC_API_KEY blank for stub mode
```

### 2. Run the whole stack with Docker
```bash
docker compose -f infra/docker-compose.yml up --build
# API      -> http://localhost:8080
# AI       -> grpc://localhost:9090  (container port 9001)
# Web      -> http://localhost:3000
# MinIO    -> http://localhost:9000 (S3 API), http://localhost:9001 (console)
```

### 3. Or run services individually
```bash
# AI service (apps/ai) — gRPC server on :9001
cd apps/ai && uv sync && uv run python -m app.server

# Go API (repo root), pointed at the AI service's gRPC endpoint
AI_GRPC_ADDR=localhost:9001 go run ./apps/api

# Frontend (apps/web)
cd apps/web && npm install && npm run dev
```

When running services individually, apply migrations and (optionally) the dev
seed first:
```bash
DATABASE_URL=postgres://business_lens:change_me_in_dev@localhost:5432/business_lens?sslmode=disable \
  go run ./cmd/migrate
psql "$DATABASE_URL" -f infra/seed/seed.sql   # demo org; admin@demo.test / demo12345
```
(The Docker stack runs the `migrate` step automatically before the API starts.)

### 4. Verify the stack
```bash
curl http://localhost:8080/healthz      # {"status":"ok"}
curl http://localhost:8080/readyz       # checks database + AI service
curl http://localhost:8080/v1/smoke     # Go API -> Python AI round trip

# Sign up, which bootstraps an organization and an admin session:
curl -i -X POST http://localhost:8080/v1/auth/signup \
  -H 'content-type: application/json' \
  -d '{"email":"you@example.com","password":"password1234","name":"You","organization_name":"Acme"}'
```
Or open the web app at http://localhost:3000 and create an organization.

## Testing & checks

```bash
go build ./... && go vet ./... && go test ./... -race     # Go (unit)
cd apps/ai && uv run ruff check . && uv run mypy app && uv run pytest   # Python
cd apps/web && npm run typecheck && npm run build         # Web
```

The Go **integration tests** (tenant isolation, audit, RBAC, invitations) run
against a real PostgreSQL. They skip unless `TEST_DATABASE_URL` points at a
database the test can reset (it provisions a pristine schema and a non-superuser
app role so RLS is exercised as in production):
```bash
TEST_DATABASE_URL=postgres://user:pass@localhost:5432/bltest?sslmode=disable \
  go test -p 1 ./internal/store/... ./internal/server/...
```

## Repository layout

```
apps/api/    Go core backend            apps/ai/   Python AI service
apps/web/    Next.js frontend           internal/  shared Go packages
cmd/migrate/ migration runner           workers/   Go background jobs
proto/       Go <-> Python contract     infra/     docker-compose, migrations, init, seed
evals/       NL->SQL & answer-accuracy evaluation sets
docs/        spec + implementation plan
```
