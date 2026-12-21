"""Deterministic heuristic NL→SQL planner (offline fallback).

When no LLM provider is configured, the service still needs to behave correctly:
ask for clarification when a question is ambiguous, and otherwise produce a
safe, bounded, read-only query over the governed schema. This planner does that
with transparent rules — it never invents columns or data values, and when it
cannot map the question confidently it returns a clarification instead of a
guess (spec §10). It also gives the eval harness something to measure without a
network or credentials.
"""

from __future__ import annotations

import re
from dataclasses import dataclass, field
from typing import Any

_NUMERIC = {"integer", "number"}
_STOPWORDS = {
    "the", "a", "an", "of", "for", "to", "in", "on", "by", "per", "and", "or",
    "what", "which", "how", "many", "much", "is", "are", "was", "were", "show",
    "me", "give", "get", "list", "all", "total", "number", "count", "average",
    "avg", "mean", "sum", "top", "over", "last", "this", "that", "each", "group",
    "grouped", "across", "vs", "versus", "compared", "with", "our", "my", "do",
    "does", "did", "break", "down",
}


@dataclass
class PlanResult:
    needs_clarification: bool = False
    clarification: str = ""
    options: list[dict[str, str]] = field(default_factory=list)
    sql: str = ""
    title: str = ""
    explanation: str = ""
    assumptions: list[str] = field(default_factory=list)
    metrics_used: list[str] = field(default_factory=list)
    chart_type: str = "table"


def _tokens(text: str) -> list[str]:
    return [t for t in re.findall(r"[a-z0-9_]+", text.lower())]


def _content_tokens(text: str) -> list[str]:
    return [t for t in _tokens(text) if t not in _STOPWORDS and len(t) > 1]


def _match_metric(question: str, metrics: list[Any]) -> Any | None:
    ql = question.lower()
    for m in metrics:
        if m.key and m.key.lower() in ql:
            return m
        if m.display_name and m.display_name.lower() in ql:
            return m
        for syn in m.synonyms:
            if syn and syn.lower() in ql:
                return m
    return None


def _score_dataset(tokens: list[str], dataset: Any) -> int:
    names = {dataset.name.lower(), (dataset.qualified_name or "").lower()}
    col_names = {c.name.lower() for c in dataset.columns}
    score = 0
    for t in tokens:
        if any(t in n for n in names if n):
            score += 2
        if t in col_names:
            score += 2
        # singular/plural leniency
        if t + "s" in col_names or (t.endswith("s") and t[:-1] in col_names):
            score += 1
    return score


def _find_column(tokens: list[str], dataset: Any, numeric_only: bool = False) -> Any | None:
    cols = list(dataset.columns)
    if numeric_only:
        cols = [c for c in cols if c.data_type in _NUMERIC and not c.is_primary_key]
    for t in tokens:
        for c in cols:
            cn = c.name.lower()
            if cn == t or cn == t + "s" or cn.replace("_", "") == t:
                return c
    for t in tokens:
        for c in cols:
            if t in c.name.lower():
                return c
    return None


def _group_token(question: str) -> str | None:
    m = re.search(r"\b(?:by|per|for each|across)\s+([a-z0-9_]+)", question.lower())
    return m.group(1) if m else None


def _top_n(question: str) -> int | None:
    m = re.search(r"\btop\s+(\d+)", question.lower())
    return int(m.group(1)) if m else None


def heuristic_plan(request: Any) -> PlanResult:
    """Map a question to a safe query using transparent rules, or clarify."""
    question = (request.question or "").strip()
    datasets = list(request.datasets)
    row_limit = request.row_limit or 500

    if len(question) < 3:
        return PlanResult(
            needs_clarification=True,
            clarification="What would you like to know about your data?",
        )
    if not datasets:
        return PlanResult(
            needs_clarification=True,
            clarification=(
                "There is no connected data to query yet. Connect a database or "
                "import a file first."
            ),
        )

    # 1) Governed metric match — use the one approved definition.
    metric = _match_metric(question, list(request.metrics))
    if metric is not None and metric.compiled_sql:
        grp = _group_token(question)
        assumptions = [
            f"Resolved '{metric.display_name}' from its governed definition "
            f"({metric.key}).",
        ]
        if grp:
            assumptions.append(
                f"Shown as the overall figure; a breakdown by '{grp}' needs a "
                "grouped version of this metric."
            )
        return PlanResult(
            sql=metric.compiled_sql,
            title=metric.display_name,
            explanation=(
                f"Computed the governed metric {metric.key} using its approved "
                "definition so the number matches every other surface."
            ),
            assumptions=assumptions,
            metrics_used=[metric.key],
            chart_type="kpi",
        )

    # 2) Pick the most relevant dataset.
    tokens = _content_tokens(question)
    scored = sorted(datasets, key=lambda d: _score_dataset(tokens, d), reverse=True)
    best = scored[0]
    best_score = _score_dataset(tokens, best)
    if best_score == 0:
        return PlanResult(
            needs_clarification=True,
            clarification="Which dataset should I look at?",
            options=[{"label": d.name, "value": d.name} for d in datasets[:6]],
        )
    # Ambiguous: a near-tie between two datasets.
    if len(scored) > 1 and _score_dataset(tokens, scored[1]) == best_score:
        return PlanResult(
            needs_clarification=True,
            clarification="Which dataset should I use for this question?",
            options=[
                {"label": scored[0].name, "value": scored[0].name},
                {"label": scored[1].name, "value": scored[1].name},
            ],
        )

    ql = question.lower()
    group_col = None
    grp_tok = _group_token(question)
    if grp_tok:
        group_col = _find_column([grp_tok], best)

    # 3) Aggregation intent.
    agg_sql = None
    agg_label = None
    if re.search(r"\bhow many\b|\bcount\b|\bnumber of\b", ql):
        agg_sql = "COUNT(*)"
        agg_label = "count"
    elif re.search(r"\b(total|sum)\b", ql):
        col = _find_column(tokens, best, numeric_only=True)
        if col is not None:
            agg_sql = f'SUM("{col.name}")'
            agg_label = f"total {col.name}"
    elif re.search(r"\b(average|avg|mean)\b", ql):
        col = _find_column(tokens, best, numeric_only=True)
        if col is not None:
            agg_sql = f'AVG("{col.name}")'
            agg_label = f"average {col.name}"

    top_n = _top_n(question)
    assumptions = [
        "Generated by the offline heuristic planner (no LLM configured); "
        "review the SQL before relying on it."
    ]

    if agg_sql is not None and group_col is not None:
        limit = top_n or row_limit
        sql = (
            f'SELECT "{group_col.name}", {agg_sql} AS value\n'
            f"FROM {best.name}\n"
            f'GROUP BY "{group_col.name}"\n'
            f"ORDER BY value DESC\n"
            f"LIMIT {limit}"
        )
        return PlanResult(
            sql=sql,
            title=f"{agg_label} by {group_col.name}".capitalize(),
            explanation=(
                f"Grouped {best.name} by {group_col.name} and computed {agg_label}, "
                "ordered from highest to lowest."
            ),
            assumptions=assumptions,
            chart_type="bar",
        )
    if agg_sql is not None:
        sql = f"SELECT {agg_sql} AS value\nFROM {best.name}\nLIMIT 1"
        return PlanResult(
            sql=sql,
            title=agg_label.capitalize() if agg_label else best.name,
            explanation=f"Computed {agg_label} across {best.name}.",
            assumptions=assumptions,
            chart_type="kpi",
        )

    # 4) No clear aggregation: return a bounded sample so the user sees the data,
    # and invite a sharper question.
    limit = top_n or min(row_limit, 50)
    sql = f"SELECT *\nFROM {best.name}\nLIMIT {limit}"
    assumptions.append(
        "No specific metric or aggregation was detected, so this shows a sample "
        "of rows. Try 'total <column>', 'count', or 'average <column> by <column>'."
    )
    return PlanResult(
        sql=sql,
        title=f"Sample of {best.name}",
        explanation=f"Returned a bounded sample of {best.name} to explore.",
        assumptions=assumptions,
        chart_type="table",
    )
