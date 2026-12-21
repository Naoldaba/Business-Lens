"""AI Data Analyst: natural-language question understanding and NL→SQL.

This package owns the Python half of Phase 4 (docs/implementation_plan.md): it
turns a question plus grounding context (discovered schema + governed metrics)
into either a clarification or a read-only SQL plan. It never executes SQL and
never touches business rows — the Go backend owns the safety gate and execution.
"""

from __future__ import annotations

from app.analyst.nl2sql import PROMPT_VERSION, QueryPlan, generate_query

__all__ = ["generate_query", "QueryPlan", "PROMPT_VERSION"]
