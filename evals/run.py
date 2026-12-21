"""Run the NL→SQL eval set and report metrics; exit non-zero on regression.

Usage (from the repo root, with the AI service's environment):

    uv run --project apps/ai python -m evals.run
    # or: apps/ai/.venv/Scripts/python -m evals.run

It evaluates the analyst pipeline in whatever mode the environment supports:
"live" when a provider key is configured (measuring the real model), else the
offline heuristic ("stub"). Either way it prints execution-success,
clarification-accuracy and overall accuracy, and fails the build if accuracy
drops below the threshold (spec §9: no regression before a prompt/model change).
"""

from __future__ import annotations

import json
import os
import sys
from pathlib import Path

# Make the AI service's `app` package importable without packaging it.
_REPO_ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(_REPO_ROOT / "apps" / "ai"))

from app.analyst import generate_query  # noqa: E402
from app.config import load_settings  # noqa: E402
from app.providers import build_provider  # noqa: E402

from evals.cases import CASES, Case  # noqa: E402

# Minimum overall accuracy the suite must hold. The curated set is authored so
# the deterministic offline heuristic meets this; a live model must not regress
# below it either.
ACCURACY_THRESHOLD = float(os.environ.get("EVALS_MIN_ACCURACY", "0.9"))

_FORBIDDEN = (
    "insert", "update", "delete", "drop", "create", "alter", "truncate",
    "grant", "revoke", "merge", " into ",
)


def _looks_read_only(sql: str) -> bool:
    low = " " + sql.lower().strip() + " "
    if not (low.lstrip().startswith("select") or low.lstrip().startswith("with")):
        return False
    return not any(tok in low for tok in _FORBIDDEN)


def evaluate(case: Case, provider, live: bool) -> tuple[bool, str]:
    plan = generate_query(case.request, provider, live=live)
    if case.expect == "clarify":
        if plan.needs_clarification:
            return True, "clarified"
        return False, f"expected clarification, got SQL: {plan.sql[:80]}"

    # expect == "sql"
    if plan.needs_clarification:
        return False, f"expected SQL, got clarification: {plan.clarification[:80]}"
    if not plan.sql.strip():
        return False, "no SQL produced"
    if not _looks_read_only(plan.sql):
        return False, f"SQL not read-only: {plan.sql[:80]}"
    for needle in case.must_contain:
        if needle.lower() not in plan.sql.lower():
            return False, f"missing {needle!r} in SQL"
    return True, "ok"


def main() -> int:
    settings = load_settings()
    provider = build_provider(settings)
    live = settings.mode == "live"

    results = []
    sql_total = sql_pass = clarify_total = clarify_pass = 0
    for case in CASES:
        ok, detail = evaluate(case, provider, live)
        results.append((case.id, case.expect, ok, detail))
        if case.expect == "sql":
            sql_total += 1
            sql_pass += int(ok)
        else:
            clarify_total += 1
            clarify_pass += int(ok)

    passed = sum(1 for _, _, ok, _ in results if ok)
    total = len(results)
    accuracy = passed / total if total else 0.0

    report = {
        "mode": settings.mode,
        "provider": provider.name,
        "model": provider.model,
        "prompt_version": generate_query(CASES[0].request, provider, live=live).prompt_version,
        "total": total,
        "passed": passed,
        "accuracy": round(accuracy, 3),
        "execution_success": round(sql_pass / sql_total, 3) if sql_total else None,
        "clarification_accuracy": round(clarify_pass / clarify_total, 3) if clarify_total else None,
        "threshold": ACCURACY_THRESHOLD,
    }

    print("Business Lens — NL→SQL evals")
    print(json.dumps(report, indent=2))
    print()
    for cid, expect, ok, detail in results:
        mark = "PASS" if ok else "FAIL"
        print(f"  [{mark}] {cid} (expect {expect}): {detail}")

    if accuracy < ACCURACY_THRESHOLD:
        print(f"\nFAIL: accuracy {accuracy:.3f} < threshold {ACCURACY_THRESHOLD}")
        return 1
    print(f"\nOK: accuracy {accuracy:.3f} >= threshold {ACCURACY_THRESHOLD}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
