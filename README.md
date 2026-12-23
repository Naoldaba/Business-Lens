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
cp .env.example .env
```
Fill in values. The LLM is **provider-agnostic**: set `LLM_PROVIDER`
(`anthropic`, `google`/`gemini`, or `openai`), `LLM_MODEL`, and the matching key
(`ANTHROPIC_API_KEY` / `GEMINI_API_KEY` / `OPENAI_API_KEY`). Leave the key blank
to run the AI service in **stub mode** — deterministic and fully offline, no
network or credentials needed. Example for Gemini:
```bash
LLM_PROVIDER=google
LLM_MODEL=gemini-3.8-flash
GEMINI_API_KEY=your_key
```

### 2. Run the whole stack with Docker
```bash
docker compose -f infra/docker-compose.yml up --build \
  postgres redis migrate api ai web
# API  -> http://localhost:8080
# AI   -> grpc://localhost:9090  (container port 9001)
# Web  -> http://localhost:3000
```
`migrate` applies the schema and exits before the API starts, and the `ai`
service loads the repo-root `.env` directly so your `LLM_PROVIDER` choice is
honored. The services are listed explicitly to skip the optional **MinIO**
container — object storage is not required to run the app (see
[Object storage](#object-storage-optional)).

Load the dev seed once (demo org; `admin@demo.test` / `demo12345`):
```bash
# bash / macOS / Linux
docker compose -f infra/docker-compose.yml exec -T postgres \
  psql -U business_lens -d business_lens < infra/seed/seed.sql
```
```powershell
# Windows PowerShell — '<' redirection is unsupported, so pipe the file in
Get-Content infra/seed/seed.sql | docker compose -f infra/docker-compose.yml exec -T postgres psql -U business_lens -d business_lens
```

Already built? Start again without rebuilding (`-d` runs detached):
```bash
docker compose -f infra/docker-compose.yml up -d postgres redis migrate api ai web
docker compose -f infra/docker-compose.yml logs -f        # follow logs
docker compose -f infra/docker-compose.yml down           # stop (DB volume persists)
```

### 3. Or run the app services natively (live logs per service)
Keep Postgres, Redis, and the one-shot migration in Docker — they need the DB
superuser — and run the three app services natively, each in its own terminal
streaming its own logs. `.env` already points at `localhost` for this.
```bash
docker compose -f infra/docker-compose.yml up -d postgres redis migrate   # + seed, as above
```
Then, in three terminals:
```bash
# 1) AI service (apps/ai) — gRPC on :9001
cd apps/ai && uv sync && uv run python -m app.server

# 2) Go API (repo root) — reads .env (localhost DB/Redis, AI at :9001)
go run ./apps/api

# 3) Frontend (apps/web)
cd apps/web && npm install && npm run dev
```
The Go API connects as the least-privilege `bl_app` role, which is why
migrations and the seed run through Docker's superuser `migrate` step rather
than natively. No Node locally? Run the first two natively and keep just the web
container: `docker compose -f infra/docker-compose.yml up -d web`.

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
