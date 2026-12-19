"""Anthropic Claude implementation of LLMProvider.

The `anthropic` package is imported lazily inside methods so the module (and
therefore the whole service) imports cleanly even when the dependency or a
network connection is unavailable — the service still runs in stub mode.
"""

from __future__ import annotations


class ClaudeProvider:
    def __init__(self, *, api_key: str, model: str) -> None:
        self._api_key = api_key
        self._model = model

    @property
    def name(self) -> str:
        return "anthropic"

    @property
    def model(self) -> str:
        return self._model

    def complete(self, prompt: str, *, max_tokens: int = 1024) -> str:
        from anthropic import Anthropic  # lazy import

        client = Anthropic(api_key=self._api_key)
        message = client.messages.create(
            model=self._model,
            max_tokens=max_tokens,
            messages=[{"role": "user", "content": prompt}],
        )
        parts = [block.text for block in message.content if block.type == "text"]
        return "".join(parts)
