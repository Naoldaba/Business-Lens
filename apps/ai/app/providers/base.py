"""Provider-independent LLM interface."""

from __future__ import annotations

from typing import Protocol, runtime_checkable


@runtime_checkable
class LLMProvider(Protocol):
    """Minimal LLM interface the AI service depends on.

    Phase 0 needs only `name`/`model` metadata and a `complete` call. Later
    phases extend this (streaming, tool use, structured outputs) without the
    rest of the service needing to know which vendor is behind it.
    """

    @property
    def name(self) -> str:
        """Short provider identifier, e.g. "anthropic" or "stub"."""
        ...

    @property
    def model(self) -> str:
        """The default model id this provider uses."""
        ...

    def complete(self, prompt: str, *, max_tokens: int = 1024) -> str:
        """Return a completion for the given prompt."""
        ...
