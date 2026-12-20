"""gRPC servicer implementing the businesslens.v1.AIService contract.

Kept separate from the server bootstrap (app/server.py) so it can be unit-tested
by calling the method directly, without binding a socket.
"""

from __future__ import annotations

from typing import Any

from app.config import Settings
from app.pb import ai_pb2, ai_pb2_grpc
from app.providers import LLMProvider


class AIServicer(ai_pb2_grpc.AIServiceServicer):
    """Implements the AIService RPCs. Phase 0/1: Ping only."""

    def __init__(self, settings: Settings, provider: LLMProvider) -> None:
        self._settings = settings
        self._provider = provider

    def Ping(self, request: Any, context: Any) -> Any:  # noqa: N802 (gRPC name)
        """Return the service identity and mode (live | stub)."""
        return ai_pb2.PingResponse(
            service="business-lens-ai",
            status="ok",
            model=self._provider.model,
            mode=self._settings.mode,
        )
