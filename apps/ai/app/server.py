"""gRPC server entry point for the Business Lens AI service.

The interservice contract (proto/businesslens/v1/ai.proto) is served here over
gRPC — this is what the Go backend calls. A standard gRPC health service is
registered for liveness/readiness probes.

Run with:  uv run python -m app.server
"""

from __future__ import annotations

import logging
from concurrent import futures

import grpc
from grpc_health.v1 import health, health_pb2, health_pb2_grpc

from app.config import load_settings
from app.pb import ai_pb2_grpc
from app.providers import build_provider
from app.service import AIServicer

logger = logging.getLogger(__name__)

# The gRPC health "service name" clients check for this API.
HEALTH_SERVICE = "businesslens.v1.AIService"


def build_server(max_workers: int = 10) -> tuple[grpc.Server, str]:
    """Build (but do not start) the gRPC server; return it and its address."""
    settings = load_settings()
    provider = build_provider(settings)

    server = grpc.server(futures.ThreadPoolExecutor(max_workers=max_workers))
    ai_pb2_grpc.add_AIServiceServicer_to_server(AIServicer(settings, provider), server)

    health_servicer = health.HealthServicer()
    health_pb2_grpc.add_HealthServicer_to_server(health_servicer, server)
    health_servicer.set("", health_pb2.HealthCheckResponse.SERVING)
    health_servicer.set(HEALTH_SERVICE, health_pb2.HealthCheckResponse.SERVING)

    address = f"{settings.host}:{settings.grpc_port}"
    server.add_insecure_port(address)
    logger.info(
        "AI gRPC server configured on %s (mode=%s, model=%s)",
        address,
        settings.mode,
        provider.model,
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
