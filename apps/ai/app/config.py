"""Configuration for the AI service.

Settings are read from a .env file (repo root) and the environment rather than
hardcoded, via pydantic-settings. Values set in the real environment win over
the .env file, and a missing .env is fine (Docker and CI populate the
environment directly). Secrets (the active provider's API key) come from .env in
dev and a secret store in prod (see docs/implementation_plan.md).

LLM access is provider-agnostic (spec §9): LLM_PROVIDER selects the vendor and
LLM_MODEL names the model, both independent of any one vendor. The credential
stays provider-specific (ANTHROPIC_API_KEY, OPENAI_API_KEY, …) because each
vendor's SDK authenticates with its own key — only the selected provider's key
needs a value.
"""

from __future__ import annotations

from pydantic import AliasChoices, Field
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
    # PORT is accepted as a fallback so platforms that inject it (e.g. Render
    # web services) are honored without extra configuration; AI_GRPC_PORT wins.
    grpc_port: int = Field(
        default=9001,
        validation_alias=AliasChoices("AI_GRPC_PORT", "PORT"),
    )
    environment: str = Field(default="development", validation_alias="ENVIRONMENT")

    # Shared-secret token the backend must present (as x-ai-token metadata) to
    # call this service. When set, the server rejects unauthenticated calls;
    # leave empty on a private network to disable the check. Set the same value
    # here and as AI_SHARED_SECRET on the Go backend.
    ai_shared_secret: str = Field(default="", validation_alias="AI_SHARED_SECRET")

    # Provider-agnostic LLM selection (spec §9). LLM_PROVIDER picks the vendor;
    # LLM_MODEL names the model. ANTHROPIC_MODEL is still accepted as an alias of
    # LLM_MODEL for backward compatibility.
    llm_provider: str = Field(default="anthropic", validation_alias="LLM_PROVIDER")
    llm_model: str = Field(
        default="claude-opus-4-8",
        validation_alias=AliasChoices("LLM_MODEL", "ANTHROPIC_MODEL"),
    )

    # One credential per provider; only the selected provider's key is required.
    # A blank key => the service runs in stub mode (no live LLM calls), so the
    # smoke call and tests run fully offline. Add a field here when wiring a new
    # provider, and map it in `active_api_key`.
    anthropic_api_key: str = Field(default="", validation_alias="ANTHROPIC_API_KEY")
    gemini_api_key: str = Field(
        default="",
        validation_alias=AliasChoices("GEMINI_API_KEY", "GOOGLE_API_KEY"),
    )
    openai_api_key: str = Field(default="", validation_alias="OPENAI_API_KEY")

    @property
    def active_api_key(self) -> str:
        """Return the API key for the selected provider (empty if unset)."""
        keys = {
            "anthropic": self.anthropic_api_key,
            "google": self.gemini_api_key,
            "gemini": self.gemini_api_key,
            "openai": self.openai_api_key,
        }
        return keys.get(self.llm_provider.lower(), "")

    @property
    def mode(self) -> str:
        """Return "live" when the selected provider has a key, else "stub"."""
        return "live" if self.active_api_key else "stub"


def load_settings() -> Settings:
    """Build Settings from the .env file and environment."""
    return Settings()
