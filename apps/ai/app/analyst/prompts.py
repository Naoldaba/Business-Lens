"""Prompt construction for NL→SQL (versioned per spec §9).

The prompt is grounded strictly in the schema and governed metrics passed from
the Go backend. The model is told to prefer governed metric definitions, to ask
for clarification rather than guess, and to emit only read-only SQL — mirroring
the product's non-negotiable rules (spec §4, §10). It must answer as JSON so the
service can parse a structured plan deterministically.
"""

from __future__ import annotations

from typing import Any

# Bump when the prompt or output contract changes; recorded on every answer so
# results stay auditable and reproducible (spec §9).
PROMPT_VERSION = "nl2sql-2026-12-21"

SYSTEM_PROMPT = """You are the Business Lens AI Data Analyst. You translate a \
business question into ONE read-only SQL SELECT query for PostgreSQL, grounded \
ONLY in the schema and governed metrics provided.

Hard rules:
- Output read-only SQL only: a single SELECT (optionally with CTEs). Never \
INSERT/UPDATE/DELETE/DDL or any statement that changes data or settings.
- Use ONLY the tables and columns listed in the context. Reference a table by \
the exact `name` given for it. Never invent tables, columns, or data values.
- Prefer a governed metric's definition when the question matches one, so the \
answer uses the one approved meaning. List any metric keys you used.
- If the question is ambiguous (unclear metric, time range, grain, or filter), \
DO NOT guess. Ask ONE concise clarifying question and offer options.
- Always bound the query with a LIMIT.
- State your assumptions and any data limitations plainly.

Respond with STRICT JSON only (no prose, no markdown fence), with this shape:
{
  "needs_clarification": bool,
  "clarification": string,              // the question to ask, if any
  "options": [{"label": string, "value": string}],
  "sql": string,                        // read-only SELECT, empty if clarifying
  "title": string,                      // a short headline for the answer
  "explanation": string,                // plain-language narrative of the query
  "assumptions": [string],              // assumptions + data limitations
  "metrics_used": [string],             // governed metric keys referenced
  "chart_type": "bar" | "line" | "table" | "kpi"
}
"""


def _columns_block(cols: list[Any]) -> str:
    lines = []
    for c in cols:
        bits = [f"{c.name} ({c.data_type}"]
        if c.is_primary_key:
            bits.append(", pk")
        bits.append(")")
        line = "".join(bits)
        if c.description:
            line += f" — {c.description}"
        if c.sample_values:
            sample = ", ".join(list(c.sample_values)[:5])
            line += f" e.g. {sample}"
        lines.append("    - " + line)
    return "\n".join(lines)


def build_user_prompt(request: Any) -> str:
    """Render the grounding context + question into the user turn."""
    parts: list[str] = []
    parts.append(f"Question: {request.question}")
    parts.append(f"SQL dialect: {request.dialect or 'postgres'}")
    parts.append(f"Row limit: {request.row_limit or 500}")

    if request.prior_question:
        parts.append(
            f"\nPrevious turn (for context): {request.prior_question}"
            + (f"\nPrevious SQL: {request.prior_sql}" if request.prior_sql else "")
        )

    parts.append("\nTables you may query (use the exact name in FROM):")
    for d in request.datasets:
        header = f"\n- name: {d.name}"
        if d.qualified_name and d.qualified_name != d.name:
            header += f"  (source table: {d.qualified_name})"
        header += f"  [{d.kind}"
        if d.row_count:
            header += f", ~{d.row_count} rows"
        header += "]"
        if d.description:
            header += f"\n  {d.description}"
        parts.append(header)
        parts.append(_columns_block(list(d.columns)))

    if request.relationships:
        parts.append("\nJoin paths (foreign keys):")
        for r in request.relationships:
            parts.append(f"  - {r.from_table}.{r.from_column} -> {r.to_table}.{r.to_column}")

    if request.metrics:
        parts.append("\nGoverned metrics (prefer these definitions):")
        for m in request.metrics:
            line = f"  - {m.key}: {m.display_name}"
            if m.description:
                line += f" — {m.description}"
            if m.synonyms:
                line += f"  (synonyms: {', '.join(m.synonyms)})"
            parts.append(line)
            if m.compiled_sql:
                parts.append(f"      resolved SQL: {m.compiled_sql}")

    parts.append("\nReturn STRICT JSON per the system contract.")
    return "\n".join(parts)
