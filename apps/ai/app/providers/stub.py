"""Offline stub provider.

Used when no API key is configured so dev and CI run without credentials or
network. It deliberately never fabricates analytical data — it only echoes a
clearly-labelled placeholder (spec §10: never invent data).
"""

from __future__ import annotations


class StubProvider:
    def __init__(self, *, model: str) -> None:
        self._model = model

    @property
    def name(self) -> str:
        return "stub"

    @property
    def model(self) -> str:
        return self._model

    def complete(self, prompt: str, *, max_tokens: int = 1024) -> str:
        return (
            "[stub mode: no LLM configured. Set the selected provider's API key "
            "(e.g. ANTHROPIC_API_KEY or GEMINI_API_KEY) to enable live completions.]"
        )
