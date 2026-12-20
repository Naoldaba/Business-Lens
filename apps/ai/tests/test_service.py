"""Tests for the gRPC servicer and the HTTP liveness app."""

from __future__ import annotations

import grpc
import pytest
from fastapi.testclient import TestClient

from app.config import Settings
from app.main import app
from app.providers import ClaudeProvider, GeminiProvider, StubProvider, build_provider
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


def test_provider_selection() -> None:
    # Default provider (anthropic) with no key => offline stub.
    assert isinstance(build_provider(Settings(anthropic_api_key="")), StubProvider)
    # Anthropic selected with a key => Claude.
    anthropic = build_provider(Settings(llm_provider="anthropic", anthropic_api_key="sk-x"))
    assert isinstance(anthropic, ClaudeProvider)
    # Gemini selected with a key => Gemini (accepts "google" or "gemini").
    gemini = build_provider(
        Settings(llm_provider="gemini", gemini_api_key="g-x", llm_model="gemini-2.5-pro")
    )
    assert isinstance(gemini, GeminiProvider)
    assert gemini.name == "google"
    assert gemini.model == "gemini-2.5-pro"
    # Gemini selected without a key => offline stub (no credentials needed).
    assert isinstance(build_provider(Settings(llm_provider="google")), StubProvider)
    # An unimplemented provider fails loudly rather than using the wrong vendor.
    with pytest.raises(ValueError, match="unsupported LLM_PROVIDER"):
        build_provider(Settings(llm_provider="mistral"))


def test_build_server_registers_health(monkeypatch) -> None:  # type: ignore[no-untyped-def]
    # The server builds and binds without error, and exposes the gRPC health
    # service for the API's readiness probe. Bind an ephemeral port (:0) so the
    # test never collides with a running server.
    monkeypatch.setenv("AI_GRPC_PORT", "0")
    server, _address = build_server()
    assert HEALTH_SERVICE == "businesslens.v1.AIService"
    # grpc.Server has no public introspection; a successful build is the check.
    assert isinstance(server, grpc.Server)
