"""Forecasting & what-if analysis (Phase 11).

This package owns the Python half of Phase 11 (docs/implementation_plan.md): it
projects one already-aggregated governed-metric series forward into point
forecasts with a confidence band and best / expected / worst scenarios, and it
back-tests the method on a held-out tail so its track record is visible.

Like the insight detector it never touches business rows (the Go plane resolves
each metric to a bounded series first) and it never presents a projection as a
fact: every forecast carries a confidence range and explicit assumptions, and the
scenarios make the uncertainty plain (spec §3.F, §10).

Forecasting is deterministic (no LLM, no network, standard-library math only), so
it runs offline, is reproducible, and the eval harness can measure it.
"""

from __future__ import annotations

from app.forecasting.forecaster import METHOD_VERSION, forecast_series

__all__ = ["forecast_series", "METHOD_VERSION"]
