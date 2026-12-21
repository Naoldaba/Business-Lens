# evals

NL→SQL and answer-accuracy evaluation sets (Python). Spec §9 requires
evaluation and regression testing **before** any model or prompt change, and
spec §8 measures SQL execution success and answer accuracy against a curated
set.

## Running

From the repo root, using the AI service's environment:

```bash
uv run --project apps/ai python -m evals.run
# or, without uv:
apps/ai/.venv/Scripts/python -m evals.run   # Windows
apps/ai/.venv/bin/python   -m evals.run     # POSIX
```

The harness evaluates the analyst pipeline (`apps/ai/app/analyst`) in whatever
mode the environment supports:

- **stub** — no provider key configured (CI default). The deterministic offline
  heuristic planner is measured, so the suite runs with no network or secrets.
- **live** — a provider key is set (`ANTHROPIC_API_KEY`, …); the real model is
  measured, which is the baseline to hold before any prompt/model change.

It prints a JSON report (mode, provider, prompt version, overall accuracy,
execution-success, clarification-accuracy) plus a per-case pass/fail list, and
**exits non-zero** when overall accuracy falls below the threshold
(`EVALS_MIN_ACCURACY`, default 0.9). CI gates releases on it.

## Adding cases

Add a `Case` to `evals/cases.py`. Each case states the expectation — a
`clarify` (ambiguous question → the analyst must ask, never guess) or a `sql`
result with `must_contain` structural checks. The request shims duck-type the
gRPC messages, so cases need no server or protobufs.
