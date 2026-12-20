"""Tests for the gRPC servicer and the HTTP liveness app."""

from __future__ import annotations

import grpc
from fastapi.testclient import TestClient

from app.config import Settings
from app.main import app
from app.providers import build_provider
from app.server import HEALTH_SERVICE, build_server
from app.service import AIServicer


def test_healthz_liveness() -> None:
    client = TestClient(app)
    resp = client.get("/healthz")
    assert resp.status_code == 200
    assert resp.json() == {"status": "ok"}


def test_ping_servicer_stub_mode() -> None:
    settings = Settings(anthropic_api_key="")  # no key => stub mode
    servicer = AIServicer(settings, build_provider(settings))

    resp = servicer.Ping(object(), None)

    assert resp.service == "business-lens-ai"
    assert resp.status == "ok"
    assert resp.mode == "stub"
    assert resp.model


def test_build_server_registers_health(monkeypatch) -> None:  # type: ignore[no-untyped-def]
    # The server builds and binds without error, and exposes the gRPC health
    # service for the API's readiness probe. Bind an ephemeral port (:0) so the
    # test never collides with a running server.
    monkeypatch.setenv("AI_GRPC_PORT", "0")
    server, _address = build_server()
    assert HEALTH_SERVICE == "businesslens.v1.AIService"
    # grpc.Server has no public introspection; a successful build is the check.
    assert isinstance(server, grpc.Server)
