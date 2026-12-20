"""Configuration for the AI service.

Settings are read from a .env file (repo root) and the environment rather than
hardcoded, via pydantic-settings. Values set in the real environment win over
the .env file, and a missing .env is fine (Docker and CI populate the
environment directly). Secrets (ANTHROPIC_API_KEY) come from .env in dev and a
secret store in prod (see docs/implementation_plan.md).
"""

from __future__ import annotations

from pydantic import Field
from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    # Load the repo-root .env whether the service is started from apps/ai or the
    # repo root; real environment variables take precedence.
    model_config = SettingsConfigDict(
        env_file=(".env", "../.env", "../../.env"),
        env_file_encoding="utf-8",
        extra="ignore",
        populate_by_name=True,
    )

    host: str = Field(default="0.0.0.0", validation_alias="AI_HOST")
    port: int = Field(default=8001, validation_alias="AI_PORT")
    # gRPC is the interservice transport (the Go backend calls this service).
    grpc_port: int = Field(default=9001, validation_alias="AI_GRPC_PORT")
    environment: str = Field(default="development", validation_alias="ENVIRONMENT")

    # Blank key => the service runs in stub mode (no live LLM calls). This lets
    # the smoke call and tests run fully offline.
    anthropic_api_key: str = Field(default="", validation_alias="ANTHROPIC_API_KEY")
    anthropic_model: str = Field(default="claude-opus-4-8", validation_alias="ANTHROPIC_MODEL")

    @property
    def mode(self) -> str:
        """Return "live" when an API key is configured, else "stub"."""
        return "live" if self.anthropic_api_key else "stub"


def load_settings() -> Settings:
    """Build Settings from the .env file and environment."""
    return Settings()
