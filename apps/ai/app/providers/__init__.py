"""LLM provider abstraction.

Spec §9 requires provider-independent orchestration, so all LLM access goes
through the LLMProvider protocol rather than a hard dependency on one vendor.
"""

from __future__ import annotations

from app.config import Settings
from app.providers.base import LLMProvider
from app.providers.claude import ClaudeProvider
from app.providers.stub import StubProvider


def build_provider(settings: Settings) -> LLMProvider:
    """Select a provider from configuration.

    Falls back to the offline stub when no API key is set, so dev and tests
    run without network access or credentials.
    """
    if settings.anthropic_api_key:
        return ClaudeProvider(
            api_key=settings.anthropic_api_key,
            model=settings.anthropic_model,
        )
    return StubProvider(model=settings.anthropic_model)


__all__ = ["LLMProvider", "ClaudeProvider", "StubProvider", "build_provider"]
