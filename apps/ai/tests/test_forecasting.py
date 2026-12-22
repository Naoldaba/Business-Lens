"""Tests for the Phase 11 forecaster (offline, deterministic).

The forecaster must project a series forward with a confidence band that widens
with the horizon, produce best/expected/worst scenarios, honour a what-if
adjustment, back-test its accuracy when there is enough history, and refuse to
forecast (ok=False) when there is too little — never inventing a number (spec
§3.F, §10).
"""

from __future__ import annotations

from app.config import Settings
from app.pb import ai_pb2
from app.providers import build_provider
from app.service import AIServicer


def _servicer() -> AIServicer:
    settings = Settings(anthropic_api_key="")  # stub mode (forecaster is offline anyway)
    return AIServicer(settings, build_provider(settings))


def _series(key: str, values: list[float], **kw: object) -> ai_pb2.MetricSeries:
    points = []
    year, month = 2024, 1
    for v in values:
        points.append(ai_pb2.SeriesPoint(period=f"{year}-{month:02d}-01T00:00:00Z", value=v))
        month += 1
        if month > 12:
            month, year = 1, year + 1
    return ai_pb2.MetricSeries(
        metric_key=key,
        display_name=kw.get("display_name", key),  # type: ignore[arg-type]
        format=kw.get("format", "currency"),  # type: ignore[arg-type]
        grain=kw.get("grain", "month"),  # type: ignore[arg-type]
        points=points,
    )


def _req(series: ai_pb2.MetricSeries, **kw: object) -> ai_pb2.ForecastRequest:
    return ai_pb2.ForecastRequest(series=series, **kw)  # type: ignore[arg-type]


def test_projects_with_widening_band() -> None:
    s = _series("rev", [1000 + i * 40 for i in range(18)])
    resp = _servicer().Forecast(_req(s, horizon=6, confidence=0.8), None)
    assert resp.ok
    assert len(resp.points) == 6
    for p in resp.points:
        assert p.lower <= p.expected <= p.upper
    # Uncertainty compounds: the band is wider at the horizon than at the first step.
    first = resp.points[0].upper - resp.points[0].lower
    last = resp.points[-1].upper - resp.points[-1].lower
    assert last > first


def test_trend_is_carried_forward() -> None:
    s = _series("rev", [1000 + i * 50 for i in range(16)])
    resp = _servicer().Forecast(_req(s, horizon=4), None)
    assert resp.ok
    # A clearly rising series should project above its last actual.
    assert resp.points[-1].expected > 1000 + 15 * 50


def test_scenarios_bracket_the_expected_path() -> None:
    s = _series("rev", [1000 + i * 30 for i in range(16)])
    resp = _servicer().Forecast(_req(s, horizon=5), None)
    by_name = {sc.name: sc for sc in resp.scenarios}
    assert set(by_name) == {"best", "expected", "worst"}
    assert by_name["worst"].total <= by_name["expected"].total <= by_name["best"].total


def test_what_if_adjustment_raises_the_path() -> None:
    s = _series("rev", [1000 + i * 40 for i in range(16)])
    base = _servicer().Forecast(_req(s, horizon=6), None)
    bumped = _servicer().Forecast(_req(s, horizon=6, adjustment_pct=10), None)
    assert bumped.points[-1].expected > base.points[-1].expected


def test_backtest_reported_when_enough_history() -> None:
    s = _series("rev", [1000 + i * 25 for i in range(20)])
    resp = _servicer().Forecast(_req(s, horizon=4), None)
    assert resp.backtest_mape >= 0
    assert resp.backtest_points > 0
    # Assumptions always frame a forecast as an estimate, never a fact (spec §10).
    assert any("not a fact" in a.lower() for a in resp.assumptions)


def test_refuses_when_too_little_history() -> None:
    s = _series("rev", [10, 12, 11])
    resp = _servicer().Forecast(_req(s, horizon=6), None)
    assert not resp.ok
    assert not resp.points
    assert "forecast" in resp.reason.lower()


def test_non_negative_series_never_projects_below_zero() -> None:
    # A declining count series: the lower band must clamp at 0, never go negative.
    s = _series("orders", [500 - i * 45 for i in range(10)], format="integer")
    resp = _servicer().Forecast(_req(s, horizon=6, confidence=0.95), None)
    assert resp.ok
    assert all(p.lower >= 0 and p.worst >= 0 for p in resp.points)
