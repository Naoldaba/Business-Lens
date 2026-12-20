"""Optional HTTP liveness app for the Business Lens AI service.

The interservice contract is gRPC (see app/server.py and
proto/businesslens/v1/ai.proto). This tiny FastAPI app exists only for an
HTTP liveness check in environments that prefer one; it is not the
interservice transport. Run the gRPC server with `uv run python -m app.server`.
"""

from __future__ import annotations

from fastapi import FastAPI
from pydantic import BaseModel

app = FastAPI(title="Business Lens AI Service (liveness)", version="0.0.0")


class HealthResponse(BaseModel):
    status: str


@app.get("/healthz", response_model=HealthResponse)
def healthz() -> HealthResponse:
    """Liveness probe."""
    return HealthResponse(status="ok")
