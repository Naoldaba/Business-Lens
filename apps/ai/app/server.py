"""gRPC server entry point for the Business Lens AI service.

The interservice contract (proto/businesslens/v1/ai.proto) is served here over
gRPC — this is what the Go backend calls. A standard gRPC health service is
registered for liveness/readiness probes.

Run with:  uv run python -m app.server
"""

from __future__ import annotations

import logging
from concurrent import futures
from typing import Any

import grpc
from grpc_health.v1 import health, health_pb2, health_pb2_grpc

from app.config import load_settings
from app.pb import ai_pb2_grpc
from app.providers import build_provider
from app.service import AIServicer

logger = logging.getLogger(__name__)

# The gRPC health "service name" clients check for this API.
HEALTH_SERVICE = "businesslens.v1.AIService"

# Metadata key carrying the shared-secret token (mirrors the Go client).
AI_TOKEN_METADATA_KEY = "x-ai-token"


class _AuthInterceptor(grpc.ServerInterceptor):
    """Reject calls that do not present the configured shared-secret token.

    The health service is exempt so platform/Docker health probes keep working
    without the token. Only installed when a secret is configured, so private
    deployments impose no auth.
    """

    def __init__(self, token: str) -> None:
        self._token = token

        def deny(_request: Any, context: Any) -> None:
            context.abort(
                grpc.StatusCode.UNAUTHENTICATED,
                "missing or invalid AI service token",
            )

        self._deny = grpc.unary_unary_rpc_method_handler(deny)

    def intercept_service(self, continuation: Any, handler_call_details: Any) -> Any:
        method = handler_call_details.method or ""
        # Health checks must stay reachable for liveness/readiness probes.
        if method.startswith("/grpc.health."):
            return continuation(handler_call_details)
        metadata = dict(handler_call_details.invocation_metadata or ())
        if metadata.get(AI_TOKEN_METADATA_KEY) == self._token:
            return continuation(handler_call_details)
        return self._deny


def build_server(max_workers: int = 10) -> tuple[grpc.Server, str]:
    """Build (but do not start) the gRPC server; return it and its address."""
    settings = load_settings()
    provider = build_provider(settings)

    interceptors: list[grpc.ServerInterceptor] = []
    if settings.ai_shared_secret:
        interceptors.append(_AuthInterceptor(settings.ai_shared_secret))

    server = grpc.server(
        futures.ThreadPoolExecutor(max_workers=max_workers),
        interceptors=interceptors,
    )
    ai_pb2_grpc.add_AIServiceServicer_to_server(AIServicer(settings, provider), server)

    health_servicer = health.HealthServicer()
    health_pb2_grpc.add_HealthServicer_to_server(health_servicer, server)
    health_servicer.set("", health_pb2.HealthCheckResponse.SERVING)
    health_servicer.set(HEALTH_SERVICE, health_pb2.HealthCheckResponse.SERVING)

    address = f"{settings.host}:{settings.grpc_port}"
    server.add_insecure_port(address)
    logger.info(
        "AI gRPC server configured on %s (mode=%s, model=%s, auth=%s)",
        address,
        settings.mode,
        provider.model,
        "token" if settings.ai_shared_secret else "none",
    )
    return server, address


def serve() -> None:
    """Start the gRPC server and block until terminated."""
    server, address = build_server()
    server.start()
    logger.info("AI gRPC server listening on %s", address)
    server.wait_for_termination()


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO)
    serve()
