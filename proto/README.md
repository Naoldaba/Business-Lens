# Go ↔ Python service contract

The Go core backend (`apps/api`) and the Python AI service (`apps/ai`)
communicate over **HTTP/JSON**. This directory is the source of truth for that
contract. Both sides must stay in sync with what is documented here; a breaking
change gets a new version prefix (`/v1`, `/v2`, …).

> Phase 0 defines only the health/ping contract — the cross-service smoke call.
> Phase 4 adds the analysis endpoints (`/v1/analyze`, `/v1/clarify`), which keep
> business rows in the Go plane: the AI service receives schema + metric
> metadata and returns query intent / SQL, not result data (see
> `docs/implementation_plan.md`, Phase 4).

## Correlation

Every request carries an `X-Correlation-ID` header. The Go backend generates it
(or reuses an inbound one) and forwards it on every call to the AI service so a
single user action is traceable across both services (spec §9).

## Endpoints (AI service, served by `apps/ai`)

### `GET /healthz`
Liveness. Returns `200 {"status": "ok"}`.

### `GET /v1/ping`
Readiness + identity. Used by the Go backend's `GET /v1/smoke`.

Response `200`:
```json
{
  "service": "business-lens-ai",
  "status": "ok",
  "model": "claude-opus-4-8",
  "mode": "stub"
}
```
- `mode` is `"live"` when `ANTHROPIC_API_KEY` is set, else `"stub"` (offline).

## Go client

`internal/aiclient` is the Go client for this contract. The matching Go type is
`aiclient.PingResult`. When you change the contract here, update both
`internal/aiclient` and the AI service's Pydantic models in the same change.

## Why HTTP/JSON (not gRPC) in Phase 0

HTTP/JSON needs no code-generation toolchain (`protoc`), so the skeleton builds
and runs offline on a fresh checkout. If high-throughput or streaming
internal calls later justify it, migrate to gRPC and keep this document as the
record of the contract shape.
