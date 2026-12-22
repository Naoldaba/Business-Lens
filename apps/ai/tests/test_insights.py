"""Tests for the Phase 9 insight / anomaly detector (offline, deterministic).

The detector must find the obvious signals — a latest-period spike, a sustained
trend, a missed target, and a strong cross-metric correlation — and label every
one as a hypothesis, never a cause (spec §10).
"""

from __future__ import annotations

from app.config import Settings
from app.pb import ai_pb2
from app.providers import build_provider
from app.service import AIServicer


def _servicer() -> AIServicer:
    settings = Settings(anthropic_api_key="")  # stub mode (detector is offline anyway)
    return AIServicer(settings, build_provider(settings))


def _series(key: str, values: list[float], **kw: object) -> ai_pb2.MetricSeries:
    points = [
        ai_pb2.SeriesPoint(period=f"2026-{m + 1:02d}-01", value=v)
        for m, v in enumerate(values)
    ]
    return ai_pb2.MetricSeries(
        metric_key=key,
        display_name=kw.get("display_name", key),  # type: ignore[arg-type]
        format=kw.get("format", "number"),  # type: ignore[arg-type]
        grain=kw.get("grain", "month"),  # type: ignore[arg-type]
        points=points,
        has_target=bool(kw.get("has_target", False)),
        target=float(kw.get("target", 0.0)),  # type: ignore[arg-type]
        target_comparison=kw.get("target_comparison", "gte"),  # type: ignore[arg-type]
    )


def test_detects_latest_spike() -> None:
    # A stable series then a sharp jump on the last period.
    s = _series("gov", [100, 102, 98, 101, 99, 103, 200])
    resp = _servicer().DetectInsights(
        ai_pb2.DetectInsightsRequest(series=[s]), None
    )
    kinds = {i.kind for i in resp.insights}
    assert "spike" in kinds
    spike = next(i for i in resp.insights if i.kind == "spike")
    assert spike.is_hypothesis is True
    assert spike.severity in {"warning", "critical"}
    assert resp.method_version


def test_detects_trend_and_vs_target() -> None:
    # A clean rising trend that still ends below a "must be >= 300" target.
    s = _series(
        "rev",
        [100, 120, 140, 160, 180, 200, 220],
        has_target=True,
        target=300,
        target_comparison="gte",
    )
    resp = _servicer().DetectInsights(
        ai_pb2.DetectInsightsRequest(series=[s]), None
    )
    kinds = {i.kind for i in resp.insights}
    assert "trend_up" in kinds
    assert "vs_target" in kinds
    assert all(i.is_hypothesis for i in resp.insights)


def test_detects_correlation_between_metrics() -> None:
    a = _series("a", [10, 20, 30, 40, 50, 60])
    b = _series("b", [11, 21, 29, 41, 49, 61])  # tracks a almost perfectly
    resp = _servicer().DetectInsights(
        ai_pb2.DetectInsightsRequest(series=[a, b]), None
    )
    corr = [i for i in resp.insights if i.kind == "correlation"]
    assert corr, "expected a correlation signal"
    assert abs(corr[0].score) >= 0.8


def test_short_series_is_ignored() -> None:
    s = _series("tiny", [1, 2])
    resp = _servicer().DetectInsights(
        ai_pb2.DetectInsightsRequest(series=[s]), None
    )
    assert list(resp.insights) == []
