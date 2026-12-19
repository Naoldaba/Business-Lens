from fastapi.testclient import TestClient

from app.main import app

client = TestClient(app)


def test_healthz() -> None:
    resp = client.get("/healthz")
    assert resp.status_code == 200
    assert resp.json() == {"status": "ok"}


def test_ping_stub_mode() -> None:
    resp = client.get("/v1/ping")
    assert resp.status_code == 200
    body = resp.json()
    assert body["service"] == "business-lens-ai"
    assert body["status"] == "ok"
    # No API key in CI => stub mode.
    assert body["mode"] == "stub"
    assert body["model"]
