"""Deterministic time-series forecaster with confidence ranges and what-if.

Given one aggregated governed-metric series it projects the metric forward with:

- an **expected** path from additive Holt-Winters (damped linear trend, with an
  additive seasonal component when a repeating pattern is detected), falling back
  to a drift or mean model when there is too little signal;
- a **confidence band** (lower/upper) whose width grows with the horizon, derived
  from the model's in-sample one-step residuals;
- **best / expected / worst scenarios** so the outcome is always framed as a range;
- an optional **what-if adjustment** that ramps the expected path by a percentage
  so a user can simulate an optimistic or pessimistic assumption; and
- an in-sample **back-test** (MAPE over a held-out tail) so the method's track
  record is visible.

Nothing here is presented as a fact: the band, the scenarios, and the assumptions
make the uncertainty explicit (spec §3.F, §10). It is pure and offline — standard
library only, so it is reproducible and the eval harness can measure it.
"""

from __future__ import annotations

import math
import statistics
from dataclasses import dataclass, field
from datetime import datetime, timedelta
from typing import Any

# Versioned forecasting method id (spec §9): bump when the math / parameters change
# so stored forecasts stay attributable to how they were produced.
METHOD_VERSION = "forecast-v1"

# Fixed smoothing parameters keep the forecaster deterministic (no fitting search).
_ALPHA = 0.5   # level smoothing
_BETA = 0.25   # trend smoothing
_GAMMA = 0.3   # seasonal smoothing
_PHI = 0.92    # trend damping (projections flatten out, never run away)

_MIN_POINTS = 4          # below this we cannot responsibly forecast
_MAX_HORIZON = 36        # clamp so a request can never ask for an unbounded horizon
_DEFAULT_CONFIDENCE = 0.80
_SEASONAL_MIN_AC = 0.6   # lag autocorrelation at/above this enables seasonality

# How many periods ahead to default to, by grain.
_DEFAULT_HORIZON = {"day": 14, "week": 8, "month": 6, "quarter": 4, "year": 3}


@dataclass
class ForecastPoint:
    period: str
    expected: float
    lower: float
    upper: float
    best: float
    worst: float


@dataclass
class ForecastScenario:
    name: str
    total: float
    final: float
    note: str


@dataclass
class Forecast:
    metric_key: str
    ok: bool = False
    reason: str = ""
    points: list[ForecastPoint] = field(default_factory=list)
    scenarios: list[ForecastScenario] = field(default_factory=list)
    assumptions: list[str] = field(default_factory=list)
    method: str = ""
    backtest_mape: float = -1.0
    backtest_points: int = 0


# ----------------------------------------------------------------- statistics


def _norm_ppf(p: float) -> float:
    """Inverse standard-normal CDF (Acklam's rational approximation).

    Used to turn a two-sided confidence level into the band's z-multiplier, so any
    confidence in (0, 1) works without a stats dependency.
    """
    if p <= 0.0:
        return -8.0
    if p >= 1.0:
        return 8.0
    a = [-3.969683028665376e01, 2.209460984245205e02, -2.759285104469687e02,
         1.383577518672690e02, -3.066479806614716e01, 2.506628277459239e00]
    b = [-5.447609879822406e01, 1.615858368580409e02, -1.556989798598866e02,
         6.680131188771972e01, -1.328068155288572e01]
    c = [-7.784894002430293e-03, -3.223964580411365e-01, -2.400758277161838e00,
         -2.549732539343734e00, 4.374664141464968e00, 2.938163982698783e00]
    d = [7.784695709041462e-03, 3.224671290700398e-01, 2.445134137142996e00,
         3.754408661907416e00]
    plow, phigh = 0.02425, 1 - 0.02425
    if p < plow:
        q = math.sqrt(-2 * math.log(p))
        return (((((c[0]*q+c[1])*q+c[2])*q+c[3])*q+c[4])*q+c[5]) / \
               ((((d[0]*q+d[1])*q+d[2])*q+d[3])*q+1)
    if p > phigh:
        q = math.sqrt(-2 * math.log(1 - p))
        return -(((((c[0]*q+c[1])*q+c[2])*q+c[3])*q+c[4])*q+c[5]) / \
               ((((d[0]*q+d[1])*q+d[2])*q+d[3])*q+1)
    q = p - 0.5
    r = q * q
    return (((((a[0]*r+a[1])*r+a[2])*r+a[3])*r+a[4])*r+a[5])*q / \
           (((((b[0]*r+b[1])*r+b[2])*r+b[3])*r+b[4])*r+1)


def _z_for(confidence: float) -> float:
    c = confidence if 0 < confidence < 1 else _DEFAULT_CONFIDENCE
    return _norm_ppf(1 - (1 - c) / 2)


def _autocorr(values: list[float], lag: int) -> float:
    n = len(values)
    if lag <= 0 or lag >= n:
        return 0.0
    mean = statistics.fmean(values)
    denom = sum((v - mean) ** 2 for v in values)
    if denom == 0:
        return 0.0
    num = sum((values[i] - mean) * (values[i - lag] - mean) for i in range(lag, n))
    return num / denom


def _detect_season(values: list[float], grain: str) -> int:
    """Return a seasonal period (>=2) if the series repeats, else 1 (no season)."""
    n = len(values)
    if n < 8:
        return 1
    # Prefer the calendar period for the grain when the data is long enough.
    calendar = {"day": 7, "month": 12, "quarter": 4, "week": 52}.get(grain, 0)
    best_lag, best_ac = 1, 0.0
    candidates = range(2, n // 2 + 1)
    for lag in candidates:
        ac = _autocorr(values, lag)
        # Nudge the calendar period so a real weekly/yearly cycle wins ties.
        if lag == calendar:
            ac += 0.05
        if ac > best_ac:
            best_lag, best_ac = lag, ac
    return best_lag if best_ac >= _SEASONAL_MIN_AC else 1


# ----------------------------------------------------------------- model


def _holt_winters(
    values: list[float], m: int, horizon: int
) -> tuple[list[float], list[float], str]:
    """Additive Holt-Winters with damped trend.

    Returns (forecast, in_sample_one_step_errors, method). With m == 1 the seasonal
    component is inert, so this reduces to Holt's damped-trend method.
    """
    n = len(values)
    # --- initialise ------------------------------------------------------
    if m >= 2 and n >= 2 * m:
        level = statistics.fmean(values[:m])
        next_season = statistics.fmean(values[m:2 * m])
        trend = (next_season - level) / m
        season = [values[i] - level for i in range(m)]
        method = "seasonal"
    else:
        m = 1
        level = values[0]
        trend = values[1] - values[0] if n > 1 else 0.0
        season = [0.0]
        method = "holt_damped"

    errors: list[float] = []
    for t in range(n):
        s_idx = t % m
        forecast_t = level + _PHI * trend + season[s_idx]
        errors.append(values[t] - forecast_t)
        prev_level = level
        level = _ALPHA * (values[t] - season[s_idx]) + (1 - _ALPHA) * (level + _PHI * trend)
        trend = _BETA * (level - prev_level) + (1 - _BETA) * _PHI * trend
        if m >= 2:
            season[s_idx] = _GAMMA * (values[t] - level) + (1 - _GAMMA) * season[s_idx]

    # --- project forward with a geometrically-damped trend ---------------
    forecast: list[float] = []
    damp_sum = 0.0
    for h in range(1, horizon + 1):
        damp_sum += _PHI ** h
        s_idx = (n + h - 1) % m
        forecast.append(level + damp_sum * trend + (season[s_idx] if m >= 2 else 0.0))
    return forecast, errors[1:], method  # drop the first (cold-start) error


def _drift_or_mean(values: list[float], horizon: int) -> tuple[list[float], list[float], str]:
    """Fallback for short/noisy series: a drift line if there is a clear slope,
    else a flat mean."""
    n = len(values)
    mean = statistics.fmean(values)
    slope = (values[-1] - values[0]) / (n - 1) if n > 1 else 0.0
    rng = max(values) - min(values)
    if rng > 0 and abs(slope) * (n - 1) >= 0.1 * abs(mean or 1):
        base = values[-1]
        errors = [values[i] - (values[i - 1] + slope) for i in range(1, n)]
        return [base + slope * h for h in range(1, horizon + 1)], errors, "drift"
    errors = [v - mean for v in values]
    return [mean] * horizon, errors, "mean"


# ----------------------------------------------------------------- periods


def _parse_period(label: str) -> datetime | None:
    s = (label or "").strip()
    if not s:
        return None
    s = s.replace("Z", "+00:00")
    try:
        return datetime.fromisoformat(s)
    except ValueError:
        pass
    for fmt in ("%Y-%m-%d", "%Y-%m", "%Y"):
        try:
            return datetime.strptime(s[: len(fmt) + 2], fmt)
        except ValueError:
            continue
    return None


def _advance(d: datetime, grain: str, steps: int) -> datetime:
    if grain == "day":
        return d + timedelta(days=steps)
    if grain == "week":
        return d + timedelta(weeks=steps)
    if grain == "quarter":
        return _add_months(d, 3 * steps)
    if grain == "year":
        return _add_months(d, 12 * steps)
    return _add_months(d, steps)  # month (default)


def _add_months(d: datetime, months: int) -> datetime:
    total = d.month - 1 + months
    year = d.year + total // 12
    month = total % 12 + 1
    return d.replace(year=year, month=month, day=1)


def _future_labels(periods: list[str], grain: str, horizon: int) -> list[str]:
    last = _parse_period(periods[-1]) if periods else None
    if last is None:
        return [f"t+{h}" for h in range(1, horizon + 1)]
    out = []
    for h in range(1, horizon + 1):
        nxt = _advance(last, grain, h)
        out.append(nxt.date().isoformat() if isinstance(nxt, datetime) else str(nxt))
    return out


# ----------------------------------------------------------------- formatting


def _fmt(value: float, fmt: str, unit: str) -> str:
    if fmt == "percent":
        return _trim(f"{value * 100:.1f}") + "%"
    if fmt == "currency":
        return "$" + _humanize(value)
    if fmt == "integer":
        return _humanize(round(value))
    s = _humanize(value)
    return f"{s} {unit}".strip() if unit else s


def _humanize(v: float) -> str:
    a = abs(v)
    if a >= 1_000_000_000:
        return _trim(f"{v / 1_000_000_000:.2f}") + "B"
    if a >= 1_000_000:
        return _trim(f"{v / 1_000_000:.2f}") + "M"
    if a >= 1_000:
        return _trim(f"{v / 1_000:.1f}") + "K"
    if v == int(v):
        return f"{int(v)}"
    return _trim(f"{v:.2f}")


def _trim(s: str) -> str:
    return s.rstrip("0").rstrip(".") if "." in s else s


def _grain_noun(grain: str) -> str:
    return {"day": "days", "week": "weeks", "month": "months",
            "quarter": "quarters", "year": "years"}.get(grain, "periods")


# ----------------------------------------------------------------- backtest


def _backtest(values: list[float], m: int, horizon: int) -> tuple[float, int]:
    """Hold out the tail, fit on the rest, and return (MAPE%, held-out count).

    Returns (-1, 0) when there are too few points to back-test responsibly.
    """
    n = len(values)
    if n < 8:
        return -1.0, 0
    k = max(1, min(horizon, n // 4, 6))
    train, test = values[: n - k], values[n - k:]
    if len(train) < _MIN_POINTS:
        return -1.0, 0
    season = m if (m >= 2 and len(train) >= 2 * m) else 1
    fc, _, _ = _holt_winters(train, season, k)
    errs = [abs((a - f) / a) for a, f in zip(test, fc, strict=False) if a != 0]
    if not errs:
        return -1.0, 0
    return round(statistics.fmean(errs) * 100, 1), len(errs)


# ----------------------------------------------------------------- entry point


def _clean(points: list[Any]) -> tuple[list[float], list[str]]:
    values: list[float] = []
    periods: list[str] = []
    for p in points:
        v = getattr(p, "value", None)
        if v is None or (isinstance(v, float) and not math.isfinite(v)):
            continue
        values.append(float(v))
        periods.append(getattr(p, "period", "") or "")
    return values, periods


def forecast_series(request: Any) -> Forecast:
    """Project the request's single metric series forward. The result always carries
    a confidence range and assumptions, or ok=False with a reason when the series is
    too short to forecast responsibly (the Go plane then surfaces that honestly)."""
    series = request.series
    key = getattr(series, "metric_key", "") or ""
    values, periods = _clean(list(series.points))

    if len(values) < _MIN_POINTS:
        return Forecast(
            metric_key=key, ok=False,
            reason=(f"Not enough history to forecast — {len(values)} point(s), "
                    f"need at least {_MIN_POINTS}."),
        )

    grain = series.grain or "month"
    fmt, unit = series.format or "number", series.unit or ""

    horizon = int(getattr(request, "horizon", 0) or 0)
    if horizon <= 0:
        horizon = _DEFAULT_HORIZON.get(grain, 6)
    horizon = max(1, min(horizon, _MAX_HORIZON, max(2, len(values))))

    confidence = float(getattr(request, "confidence", 0) or 0)
    if not 0 < confidence < 1:
        confidence = _DEFAULT_CONFIDENCE
    z = _z_for(confidence)
    adjustment = float(getattr(request, "adjustment_pct", 0) or 0)

    m = _detect_season(values, grain)
    if m >= 2 and len(values) >= 2 * m:
        expected, errors, method = _holt_winters(values, m, horizon)
    else:
        m = 1
        expected, errors, method = _drift_or_mean(values, horizon)
        if method == "mean" and len(values) >= _MIN_POINTS:
            # Still try Holt for a trending-but-not-seasonal series.
            hw, hw_err, _ = _holt_winters(values, 1, horizon)
            if statistics.pstdev(hw_err or [0]) <= statistics.pstdev(errors or [0]):
                expected, errors, method = hw, hw_err, "holt_damped"

    sigma = statistics.pstdev(errors) if len(errors) > 1 else abs(statistics.fmean(values)) * 0.1
    non_negative = min(values) >= 0  # a count/amount series should not project below 0

    labels = _future_labels(periods, grain, horizon)
    points: list[ForecastPoint] = []
    for h in range(horizon):
        exp = expected[h]
        if adjustment:
            exp *= 1 + (adjustment / 100.0) * ((h + 1) / horizon)
        band = z * sigma * math.sqrt(h + 1)
        lower, upper = exp - band, exp + band
        if non_negative:
            lower = max(0.0, lower)
            exp = max(0.0, exp)
            upper = max(0.0, upper)
        points.append(ForecastPoint(
            period=labels[h], expected=exp, lower=lower, upper=upper,
            best=upper, worst=lower,
        ))

    scenarios = [
        ForecastScenario(
            name="expected", total=sum(p.expected for p in points),
            final=points[-1].expected,
            note=f"Central projection over the next {horizon} {_grain_noun(grain)}.",
        ),
        ForecastScenario(
            name="best", total=sum(p.best for p in points), final=points[-1].best,
            note=f"Optimistic case — upper edge of the {int(confidence * 100)}% range.",
        ),
        ForecastScenario(
            name="worst", total=sum(p.worst for p in points), final=points[-1].worst,
            note=f"Pessimistic case — lower edge of the {int(confidence * 100)}% range.",
        ),
    ]

    mape, bt_points = _backtest(values, m, horizon)

    method_label = {
        "seasonal": f"additive Holt-Winters (damped trend, season={m} {_grain_noun(grain)})",
        "holt_damped": "Holt's damped-trend exponential smoothing",
        "drift": "linear drift (recent slope carried forward)",
        "mean": "historical mean (no clear trend)",
    }.get(method, method)

    assumptions = [
        "This is a projection, not a fact — actual results will differ. Treat the "
        "range, not the single line, as the forecast.",
        f"Method: {method_label}, fit on {len(values)} {_grain_noun(grain)} of history.",
        f"The shaded band is a {int(confidence * 100)}% confidence range; it widens "
        f"further out because uncertainty compounds with the horizon.",
    ]
    if mape >= 0:
        assumptions.append(
            f"Back-test: held out the last {bt_points} {_grain_noun(grain)} and the "
            f"method missed by {mape}% on average (MAPE) — a guide to its accuracy."
        )
    else:
        assumptions.append(
            "Too little history to back-test accuracy yet; trust the range cautiously."
        )
    if adjustment:
        assumptions.append(
            f"What-if assumption applied: the expected path is adjusted by "
            f"{adjustment:+.1f}% by the end of the horizon (ramped linearly)."
        )
    assumptions.append(
        f"Projecting {horizon} {_grain_noun(grain)} ahead from "
        f"{_fmt(values[-1], fmt, unit)} (latest actual)."
    )

    return Forecast(
        metric_key=key, ok=True, points=points, scenarios=scenarios,
        assumptions=assumptions, method=method, backtest_mape=mape,
        backtest_points=bt_points,
    )
