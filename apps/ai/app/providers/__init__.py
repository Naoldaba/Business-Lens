"""LLM provider abstraction.

Spec §9 requires provider-independent orchestration, so all LLM access goes
through the LLMProvider protocol rather than a hard dependency on one vendor.
"""

from __future__ import annotations

from app.config import Settings
from app.providers.base import LLMProvider
from app.providers.claude import ClaudeProvider
from app.providers.gemini import GeminiProvider
from app.providers.openai import OpenAIProvider
from app.providers.stub import StubProvider


def build_provider(settings: Settings) -> LLMProvider:
    """Select a provider from configuration (LLM_PROVIDER + LLM_MODEL).

    Falls back to the offline stub when the selected provider has no API key, so
    dev and tests run without network access or credentials. Raises on a provider
    that isn't implemented yet, rather than silently using the wrong vendor.
    """
    provider = settings.llm_provider.lower()
    if provider == "anthropic":
        if settings.anthropic_api_key:
            return ClaudeProvider(
                api_key=settings.anthropic_api_key,
                model=settings.llm_model,
            )
        return StubProvider(model=settings.llm_model)
    if provider in ("google", "gemini"):
        if settings.gemini_api_key:
            return GeminiProvider(
                api_key=settings.gemini_api_key,
                model=settings.llm_model,
            )
        return StubProvider(model=settings.llm_model)
    if provider == "openai":
        if settings.openai_api_key:
            return OpenAIProvider(
                api_key=settings.openai_api_key,
                model=settings.llm_model,
            )
        return StubProvider(model=settings.llm_model)
    raise ValueError(
        f"unsupported LLM_PROVIDER {settings.llm_provider!r}; "
        "implemented: anthropic, google, openai"
    )


__all__ = [
    "LLMProvider",
    "ClaudeProvider",
    "GeminiProvider",
    "OpenAIProvider",
    "StubProvider",
    "build_provider",
]
