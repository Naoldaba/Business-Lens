"""Automated insights & anomaly detection (Phase 9).

This package owns the Python half of Phase 9 (docs/implementation_plan.md): it
turns already-aggregated governed-metric series into statistical signals — spikes,
drops, outliers, trends, period-over-period and vs-target movements, and
cross-metric correlations. It never touches business rows (the Go plane resolves
each metric to a bounded series first) and it never claims a cause: every signal
is labelled a hypothesis for a human to investigate (spec §10).

Detection is deterministic (no LLM, no network), so it runs offline, is
reproducible, and gives the eval harness something stable to measure — the same
design as the offline NL→SQL planner.
"""

from __future__ import annotations

from app.insights.detector import METHOD_VERSION, detect_insights

__all__ = ["detect_insights", "METHOD_VERSION"]
