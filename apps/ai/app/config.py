"""Configuration for the AI service, loaded from the environment.

Phase 0 keeps this small. Secrets (ANTHROPIC_API_KEY) come from the
environment in dev and a secret store in prod (see docs/implementation_plan.md).
"""

from __future__ import annotations

import os

from pydantic import BaseModel


class Settings(BaseModel):
    host: str = "0.0.0.0"
    port: int = 8001
    environment: str = "development"

    # Blank key => the service runs in stub mode (no live LLM calls). This lets
    # the Phase 0 smoke call and tests run fully offline.
    anthropic_api_key: str = ""
    anthropic_model: str = "claude-opus-4-8"

    @property
    def mode(self) -> str:
        """Return "live" when an API key is configured, else "stub"."""
        return "live" if self.anthropic_api_key else "stub"


def load_settings() -> Settings:
    """Build Settings from environment variables (names match .env.example)."""
    return Settings(
        host=os.getenv("AI_HOST", "0.0.0.0"),
        port=int(os.getenv("AI_PORT", "8001")),
        environment=os.getenv("ENVIRONMENT", "development"),
        anthropic_api_key=os.getenv("ANTHROPIC_API_KEY", ""),
        anthropic_model=os.getenv("ANTHROPIC_MODEL", "claude-opus-4-8"),
    )
