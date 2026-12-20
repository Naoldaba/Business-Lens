"""Google Gemini implementation of LLMProvider.

The `google-genai` package is imported lazily inside methods so the module (and
therefore the whole service) imports cleanly even when the dependency or a
network connection is unavailable — the service still runs in stub mode.
"""

from __future__ import annotations


class GeminiProvider:
    def __init__(self, *, api_key: str, model: str) -> None:
        self._api_key = api_key
        self._model = model

    @property
    def name(self) -> str:
        return "google"

    @property
    def model(self) -> str:
        return self._model

    def complete(self, prompt: str, *, max_tokens: int = 1024) -> str:
        from google import genai  # lazy import
        from google.genai import types

        client = genai.Client(api_key=self._api_key)
        response = client.models.generate_content(
            model=self._model,
            contents=prompt,
            config=types.GenerateContentConfig(max_output_tokens=max_tokens),
        )
        return response.text or ""
