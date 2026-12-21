"""NL→SQL orchestration: choose the live LLM path or the offline heuristic.

generate_query returns a QueryPlan the gRPC servicer maps onto the proto
response. It is defensive by design: a malformed or empty model response becomes
a clarification, never a fabricated query (spec §10).
"""

from __future__ import annotations

import json
import logging
from dataclasses import dataclass, field
from typing import Any

from app.analyst.planner import heuristic_plan
from app.analyst.prompts import PROMPT_VERSION, SYSTEM_PROMPT, build_user_prompt
from app.providers import LLMProvider

logger = logging.getLogger(__name__)

__all__ = ["generate_query", "QueryPlan", "PROMPT_VERSION"]


@dataclass
class QueryPlan:
    needs_clarification: bool = False
    clarification: str = ""
    options: list[dict[str, str]] = field(default_factory=list)
    sql: str = ""
    title: str = ""
    explanation: str = ""
    assumptions: list[str] = field(default_factory=list)
    metrics_used: list[str] = field(default_factory=list)
    chart_type: str = "table"
    provider: str = ""
    prompt_version: str = PROMPT_VERSION


def generate_query(request: Any, provider: LLMProvider, *, live: bool) -> QueryPlan:
    """Produce a clarification or a read-only SQL plan for the question."""
    if not live or provider.name == "stub":
        result = heuristic_plan(request)
        return _to_plan(result.__dict__, provider="stub")

    prompt = build_user_prompt(request)
    try:
        raw = provider.complete(SYSTEM_PROMPT + "\n\n" + prompt, max_tokens=1500)
    except Exception as exc:  # noqa: BLE001 — degrade to clarification, never crash
        logger.warning("LLM generate failed: %s", exc)
        return QueryPlan(
            needs_clarification=True,
            clarification=(
                "The AI service could not generate a query just now. Please try "
                "again, or rephrase your question."
            ),
            provider=provider.name,
        )

    parsed = _parse_json(raw)
    if parsed is None:
        logger.warning("LLM returned unparseable output")
        return QueryPlan(
            needs_clarification=True,
            clarification=(
                "I could not turn that into a reliable query. Could you rephrase "
                "it, or name the metric and time range you mean?"
            ),
            provider=provider.name,
        )
    return _to_plan(parsed, provider=provider.name)


def _to_plan(data: dict[str, Any], *, provider: str) -> QueryPlan:
    """Normalize a planner/LLM dict into a validated QueryPlan."""
    needs = bool(data.get("needs_clarification"))
    sql = str(data.get("sql") or "").strip()
    clarification = str(data.get("clarification") or "").strip()

    # Guard: if it is neither a clarification nor a usable query, ask rather than
    # return an empty answer (never invent data).
    if not needs and not sql:
        needs = True
        if not clarification:
            clarification = "Could you be more specific about what you want to measure?"

    options_raw = data.get("options") or []
    options: list[dict[str, str]] = []
    for o in options_raw:
        if isinstance(o, dict) and o.get("label"):
            options.append({"label": str(o["label"]), "value": str(o.get("value") or o["label"])})

    chart = str(data.get("chart_type") or "table")
    if chart not in {"bar", "line", "table", "kpi"}:
        chart = "table"

    return QueryPlan(
        needs_clarification=needs,
        clarification=clarification,
        options=options,
        sql="" if needs else sql,
        title=str(data.get("title") or "").strip(),
        explanation=str(data.get("explanation") or "").strip(),
        assumptions=[str(a) for a in (data.get("assumptions") or []) if str(a).strip()],
        metrics_used=[str(m) for m in (data.get("metrics_used") or []) if str(m).strip()],
        chart_type=chart,
        provider=provider,
        prompt_version=PROMPT_VERSION,
    )


def _parse_json(raw: str) -> dict[str, Any] | None:
    """Extract a JSON object from a model response, tolerating stray prose or a
    markdown code fence around it."""
    text = raw.strip()
    if text.startswith("```"):
        # strip a ```json ... ``` fence
        parts = text.split("```", 2)
        text = parts[1] if len(parts) > 1 else raw
        if text.lstrip().lower().startswith("json"):
            text = text.lstrip()[4:]
    start = text.find("{")
    end = text.rfind("}")
    if start < 0 or end <= start:
        return None
    candidate = text[start : end + 1]
    try:
        obj = json.loads(candidate)
    except json.JSONDecodeError:
        return None
    return obj if isinstance(obj, dict) else None
