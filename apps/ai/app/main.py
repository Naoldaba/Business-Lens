"""Business Lens AI service (FastAPI).

Phase 0 scope: health + /v1/ping (the endpoint the Go backend's smoke call
hits) and the provider abstraction. Phase 4 adds the NL->SQL analysis
endpoints; later phases add forecasting and anomaly detection.
"""

from __future__ import annotations

from fastapi import FastAPI
from pydantic import BaseModel

from app.config import load_settings
from app.providers import build_provider

settings = load_settings()
provider = build_provider(settings)

app = FastAPI(title="Business Lens AI Service", version="0.0.0")


class HealthResponse(BaseModel):
    status: str


class PingResponse(BaseModel):
    service: str
    status: str
    model: str
    mode: str  # "live" | "stub"


@app.get("/healthz", response_model=HealthResponse)
def healthz() -> HealthResponse:
    """Liveness probe."""
    return HealthResponse(status="ok")


@app.get("/v1/ping", response_model=PingResponse)
def ping() -> PingResponse:
    """Contract endpoint used by the Go backend's Phase 0 smoke call."""
    return PingResponse(
        service="business-lens-ai",
        status="ok",
        model=provider.model,
        mode=settings.mode,
    )
