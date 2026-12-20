# Go ↔ Python service contract (gRPC)

The Go core backend (`apps/api`) and the Python AI service (`apps/ai`)
communicate over **gRPC**. The `.proto` files here are the source of truth; a
breaking change gets a new version package (`businesslens.v2`, …).

> Phase 0/1 define only `AIService.Ping` — identity + readiness, used by the Go
> backend's `/v1/smoke` endpoint and readiness probe. Phase 4 adds the analysis
> RPCs, which keep business rows in the Go plane: the AI service receives
> schema + metric metadata and returns query intent / SQL, not result data (see
> `docs/implementation_plan.md`, Phase 4).

## Files

```
proto/businesslens/v1/ai.proto   the contract
proto/gen/go/...                  generated Go stubs (committed)
apps/ai/app/pb/...                generated Python stubs (committed)
proto/generate.sh                 regenerates both from the .proto
```

Generated code is **committed**, so building either service needs no `protoc`.
Regenerate after editing a `.proto`:

```bash
bash proto/generate.sh
```
Requires `protoc`, the Go plugins (`protoc-gen-go`, `protoc-gen-go-grpc`), and
the `grpcio-tools` dev dependency of `apps/ai`.

## Service

`AIService` (package `businesslens.v1`), served by `apps/ai` on `AI_GRPC_PORT`
(default 9001):

- `rpc Ping(PingRequest) returns (PingResponse)` — `PingResponse{ service,
  status, model, mode }`, where `mode` is `"live"` when `ANTHROPIC_API_KEY` is
  set, else `"stub"` (offline).

A standard **gRPC health service** (`grpc.health.v1.Health`) is also registered
for liveness/readiness probes, under service name `businesslens.v1.AIService`.

## Correlation

Every call carries an `x-correlation-id` gRPC metadata entry. The Go backend
generates it (or reuses an inbound HTTP `X-Correlation-ID`) and forwards it so a
single user action is traceable across both services (spec §9).

## Clients

- **Go:** `internal/aiclient` wraps the generated `AIServiceClient`
  (`PingResult` is the Go-facing type). Connects to `AI_GRPC_ADDR`.
- **Python:** `apps/ai/app/service.py` implements the servicer; `app/server.py`
  serves it.

When you change the contract, edit the `.proto`, run `proto/generate.sh`, and
update both clients in the same change.
