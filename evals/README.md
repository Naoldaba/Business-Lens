# evals

NL→SQL and answer-accuracy evaluation sets (Python). Spec §9 requires
evaluation and regression testing **before** any model or prompt change, and
spec §8 measures SQL execution success and answer accuracy against a curated
set.

The harness is built out in Phase 4 alongside the AI Data Analyst and must run
in CI, gating releases on no accuracy/execution-success regression.
