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
| AI service | `apps/ai` | Python / FastAPI | LLM orchestration, NL→SQL, forecasting, anomaly detection, evals. |
| Frontend | `apps/web` | Next.js / TypeScript | UI: analyst, dashboards, catalog, metrics, reports, alerts, agents, admin. |

The two backends communicate over HTTP/JSON — the contract lives in
[`proto/README.md`](proto/README.md). Business data stays in the Go plane.

## Current status

**Phase 0 — Foundation.** Running skeleton: both backend services with
health/readiness endpoints, structured logging + correlation ids, the
provider-abstracted Claude client (with an offline stub mode), a cross-service
smoke call, the first DB migration, a dev `docker-compose`, the frontend shell,
and CI. See the plan for what each later phase adds.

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
# AI       -> http://localhost:8001
# Web      -> http://localhost:3000
# MinIO UI -> http://localhost:9001
```

### 3. Or run services individually
```bash
# AI service (apps/ai)
cd apps/ai && uv sync && uv run uvicorn app.main:app --port 8001

# Go API (repo root), pointed at the AI service
AI_SERVICE_URL=http://localhost:8001 go run ./apps/api

# Frontend (apps/web)
cd apps/web && npm install && npm run dev
```

### 4. Verify the cross-service smoke call
```bash
curl http://localhost:8080/healthz      # {"status":"ok"}
curl http://localhost:8080/v1/smoke     # Go API -> Python AI round trip
```

## Testing & checks

```bash
go build ./... && go vet ./... && go test ./...          # Go
cd apps/ai && uv run ruff check . && uv run mypy app && uv run pytest   # Python
cd apps/web && npm run typecheck && npm run build         # Web
```

## Repository layout

```
apps/api/    Go core backend            apps/ai/   Python AI service
apps/web/    Next.js frontend           internal/  shared Go packages
workers/     Go background jobs         proto/     Go <-> Python contract
infra/       docker-compose, migrations, seed
evals/       NL->SQL & answer-accuracy evaluation sets
docs/        spec + implementation plan
```
