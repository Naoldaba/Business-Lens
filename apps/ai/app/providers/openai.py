"""OpenAI implementation of LLMProvider.

The `openai` package is imported lazily inside methods so the module (and
therefore the whole service) imports cleanly even when the dependency or a
network connection is unavailable — the service still runs in stub mode.
"""

from __future__ import annotations


class OpenAIProvider:
    def __init__(self, *, api_key: str, model: str) -> None:
        self._api_key = api_key
        self._model = model

    @property
    def name(self) -> str:
        return "openai"

    @property
    def model(self) -> str:
        return self._model

    def complete(self, prompt: str, *, max_tokens: int = 1024) -> str:
        from openai import OpenAI  # lazy import

        client = OpenAI(api_key=self._api_key)
        response = client.chat.completions.create(
            model=self._model,
            max_tokens=max_tokens,
            messages=[{"role": "user", "content": prompt}],
        )
        if not response.choices:
            return ""
        return response.choices[0].message.content or ""
