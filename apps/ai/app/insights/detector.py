"""Deterministic statistical insight / anomaly detector.

Given aggregated governed-metric series, it surfaces the movements a human should
look at: a latest-period spike or drop (z-score against the series baseline), an
interior outlier, a sustained trend (least-squares slope with an r² confidence),
a period-over-period change, an actual-vs-target gap, a repeating seasonal
pattern (lag autocorrelation), and strong cross-metric correlations.

Every finding is a *hypothesis*: the detector reports what the numbers show and
how strong the signal is, never why it happened. Phrasing stays careful ("may
indicate", "worth investigating") so a statistical signal is never mistaken for a
confirmed cause (spec §10). It is pure and offline — standard library only.
"""

from __future__ import annotations

import math
import statistics
from dataclasses import dataclass
from typing import Any

# Versioned detection method id (spec §9): bump when the math/thresholds change
# so stored insights remain attributable to how they were produced.
METHOD_VERSION = "insights-v1"

# Minimum points before a series can be analysed at all.
_MIN_POINTS = 4
# Default z-score threshold for spike / drop / outlier when the caller sends none.
_DEFAULT_SENSITIVITY = 2.5
# A period-over-period move at/above this fraction is notable on its own.
_PRIOR_INFO = 0.10
_PRIOR_WARN = 0.25
# Trend r² at/above this is a "clear" trend; a weaker fit stays informational.
_TREND_R2_INFO = 0.5
_TREND_R2_WARN = 0.8
# Correlation |r| at/above this across two metrics is worth flagging.
_CORR_THRESHOLD = 0.8
# Seasonality autocorrelation at/above this at some lag is worth flagging.
_SEASONAL_THRESHOLD = 0.7


@dataclass
class DetectedInsight:
    metric_key: str
    kind: str
    severity: str = "info"
    headline: str = ""
    detail: str = ""
    is_hypothesis: bool = True
    value: float = 0.0
    baseline: float = 0.0
    delta_pct: float = 0.0
    score: float = 0.0
    period: str = ""
    related_metric_key: str = ""


# ----------------------------------------------------------------- formatting


def _fmt(value: float, fmt: str, unit: str) -> str:
    """Render a value with the metric's presentation hint (mirrors the Go side)."""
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


def _pct(frac: float) -> str:
    return _trim(f"{frac * 100:.1f}") + "%"


def _severity_from_z(z: float) -> str:
    az = abs(z)
    if az >= 3.5:
        return "critical"
    if az >= 2.5:
        return "warning"
    return "info"


# ----------------------------------------------------------------- statistics


def _slope_r2(values: list[float]) -> tuple[float, float]:
    """Least-squares slope (per step) and r² of values against their index."""
    n = len(values)
    xs = list(range(n))
    mean_x = statistics.fmean(xs)
    mean_y = statistics.fmean(values)
    sxx = sum((x - mean_x) ** 2 for x in xs)
    sxy = sum((x - mean_x) * (y - mean_y) for x, y in zip(xs, values, strict=False))
    if sxx == 0:
        return 0.0, 0.0
    slope = sxy / sxx
    syy = sum((y - mean_y) ** 2 for y in values)
    if syy == 0:
        return 0.0, 0.0
    r2 = (sxy * sxy) / (sxx * syy)
    return slope, max(0.0, min(1.0, r2))


def _pearson(a: list[float], b: list[float]) -> float:
    if len(a) != len(b) or len(a) < 3:
        return 0.0
    ma, mb = statistics.fmean(a), statistics.fmean(b)
    num = sum((x - ma) * (y - mb) for x, y in zip(a, b, strict=False))
    da = math.sqrt(sum((x - ma) ** 2 for x in a))
    db = math.sqrt(sum((y - mb) ** 2 for y in b))
    if da == 0 or db == 0:
        return 0.0
    return num / (da * db)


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


# ----------------------------------------------------------------- per series


def _clean(points: list[Any]) -> tuple[list[float], list[str]]:
    """Extract finite values and their period labels in order."""
    values: list[float] = []
    periods: list[str] = []
    for p in points:
        v = getattr(p, "value", None)
        if v is None or (isinstance(v, float) and not math.isfinite(v)):
            continue
        values.append(float(v))
        periods.append(getattr(p, "period", "") or "")
    return values, periods


def _grain_noun(grain: str) -> str:
    return {
        "day": "day",
        "week": "week",
        "month": "month",
        "quarter": "quarter",
        "year": "year",
    }.get(grain, "period")


def _analyse_series(series: Any, sensitivity: float) -> list[DetectedInsight]:
    values, periods = _clean(list(series.points))
    out: list[DetectedInsight] = []
    if len(values) < _MIN_POINTS:
        return out

    name = series.display_name or series.metric_key
    fmt, unit = series.format, series.unit
    grain = _grain_noun(series.grain)
    last = values[-1]
    last_period = periods[-1] if periods else ""

    # --- Latest-period movement: spike / drop (z) else period-over-period ----
    baseline_vals = values[:-1]
    base_mean = statistics.fmean(baseline_vals)
    base_std = statistics.pstdev(baseline_vals) if len(baseline_vals) > 1 else 0.0
    prev = values[-2]
    prior_delta = (last - prev) / abs(prev) if prev else 0.0

    emitted_latest = False
    if base_std > 0:
        z = (last - base_mean) / base_std
        if abs(z) >= sensitivity:
            kind = "spike" if z > 0 else "drop"
            verb = "spiked to" if z > 0 else "dropped to"
            delta = (last - base_mean) / abs(base_mean) if base_mean else 0.0
            out.append(
                DetectedInsight(
                    metric_key=series.metric_key,
                    kind=kind,
                    severity=_severity_from_z(z),
                    headline=f"{name} {verb} {_fmt(last, fmt, unit)}",
                    detail=(
                        f"The latest {grain} ({last_period}) sits {abs(z):.1f} standard "
                        f"deviations {'above' if z > 0 else 'below'} the prior "
                        f"{len(baseline_vals)}-{grain} average of "
                        f"{_fmt(base_mean, fmt, unit)}. This is a statistical signal to "
                        f"investigate, not a confirmed cause."
                    ),
                    value=last,
                    baseline=base_mean,
                    delta_pct=delta,
                    score=abs(z),
                    period=last_period,
                )
            )
            emitted_latest = True

    if not emitted_latest and abs(prior_delta) >= _PRIOR_INFO:
        sev = "warning" if abs(prior_delta) >= _PRIOR_WARN else "info"
        direction = "rose" if prior_delta > 0 else "fell"
        out.append(
            DetectedInsight(
                metric_key=series.metric_key,
                kind="vs_prior",
                severity=sev,
                headline=f"{name} {direction} {_pct(abs(prior_delta))} vs the prior {grain}",
                detail=(
                    f"{name} moved from {_fmt(prev, fmt, unit)} to "
                    f"{_fmt(last, fmt, unit)} between the last two {grain}s "
                    f"({periods[-2] if len(periods) > 1 else '—'} → {last_period})."
                ),
                value=last,
                baseline=prev,
                delta_pct=prior_delta,
                score=abs(prior_delta),
                period=last_period,
            )
        )

    # --- Interior outlier (most extreme non-last point) ----------------------
    full_mean = statistics.fmean(values)
    full_std = statistics.pstdev(values) if len(values) > 1 else 0.0
    if full_std > 0 and len(values) >= _MIN_POINTS + 1:
        worst_i, worst_z = -1, 0.0
        for i in range(len(values) - 1):
            z = (values[i] - full_mean) / full_std
            if abs(z) > abs(worst_z) and abs(z) >= sensitivity:
                worst_i, worst_z = i, z
        if worst_i >= 0:
            out.append(
                DetectedInsight(
                    metric_key=series.metric_key,
                    kind="outlier",
                    severity=_severity_from_z(worst_z),
                    headline=f"{name} had an outlier {grain} at {periods[worst_i]}",
                    detail=(
                        f"{_fmt(values[worst_i], fmt, unit)} on {periods[worst_i]} is "
                        f"{abs(worst_z):.1f} standard deviations from the series mean of "
                        f"{_fmt(full_mean, fmt, unit)} — worth checking for a data-quality "
                        f"issue or a one-off event."
                    ),
                    value=values[worst_i],
                    baseline=full_mean,
                    delta_pct=(values[worst_i] - full_mean) / abs(full_mean) if full_mean else 0.0,
                    score=abs(worst_z),
                    period=periods[worst_i],
                )
            )

    # --- Sustained trend -----------------------------------------------------
    slope, r2 = _slope_r2(values)
    total_change = slope * (len(values) - 1)
    rel_change = total_change / abs(full_mean) if full_mean else 0.0
    if r2 >= _TREND_R2_INFO and abs(rel_change) >= 0.10:
        up = slope > 0
        out.append(
            DetectedInsight(
                metric_key=series.metric_key,
                kind="trend_up" if up else "trend_down",
                severity="warning" if r2 >= _TREND_R2_WARN else "info",
                headline=(
                    f"{name} is trending {'up' if up else 'down'} "
                    f"({'+' if up else '−'}{_pct(abs(rel_change))} over {len(values)} {grain}s)"
                ),
                detail=(
                    f"A least-squares fit over the last {len(values)} {grain}s shows a "
                    f"{'rising' if up else 'falling'} trend (r²={r2:.2f}). Trend strength is "
                    f"a statistical observation, not an explanation of the drivers."
                ),
                value=last,
                baseline=values[0],
                delta_pct=rel_change,
                score=r2,
                period=last_period,
            )
        )

    # --- Actuals vs target / budget -----------------------------------------
    if getattr(series, "has_target", False):
        target = float(series.target)
        cmp = series.target_comparison or "gte"
        missed = last < target if cmp == "gte" else last > target
        gap = (last - target) / abs(target) if target else 0.0
        if missed:
            out.append(
                DetectedInsight(
                    metric_key=series.metric_key,
                    kind="vs_target",
                    severity="critical" if abs(gap) >= 0.15 else "warning",
                    headline=(
                        f"{name} is {'below' if cmp == 'gte' else 'above'} target "
                        f"({_fmt(last, fmt, unit)} vs {_fmt(target, fmt, unit)})"
                    ),
                    detail=(
                        f"The latest {grain} is {_pct(abs(gap))} "
                        f"{'short of' if cmp == 'gte' else 'over'} the governed target of "
                        f"{_fmt(target, fmt, unit)}."
                    ),
                    value=last,
                    baseline=target,
                    delta_pct=gap,
                    score=abs(gap),
                    period=last_period,
                )
            )

    # --- Seasonality (repeating pattern via lag autocorrelation) -------------
    if len(values) >= 8:
        best_lag, best_ac = 0, 0.0
        for lag in range(2, len(values) // 2 + 1):
            ac = _autocorr(values, lag)
            if ac > best_ac:
                best_lag, best_ac = lag, ac
        if best_ac >= _SEASONAL_THRESHOLD:
            out.append(
                DetectedInsight(
                    metric_key=series.metric_key,
                    kind="seasonality",
                    severity="info",
                    headline=f"{name} shows a repeating pattern every {best_lag} {grain}s",
                    detail=(
                        f"Values correlate with themselves {best_lag} {grain}s earlier "
                        f"(autocorrelation {best_ac:.2f}), which may indicate seasonality. "
                        f"Confirm against the business calendar before acting."
                    ),
                    value=last,
                    baseline=full_mean,
                    score=best_ac,
                    period=last_period,
                )
            )

    return out


# ----------------------------------------------------------------- correlation


def _detect_correlations(series_list: list[Any]) -> list[DetectedInsight]:
    out: list[DetectedInsight] = []
    # Index each series by period so pairs can be aligned on overlapping buckets.
    indexed: list[tuple[Any, dict[str, float]]] = []
    for s in series_list:
        values, periods = _clean(list(s.points))
        if len(values) >= _MIN_POINTS:
            indexed.append((s, dict(zip(periods, values, strict=False))))

    for i in range(len(indexed)):
        for j in range(i + 1, len(indexed)):
            a_s, a_map = indexed[i]
            b_s, b_map = indexed[j]
            shared = [p for p in a_map if p in b_map]
            if len(shared) < _MIN_POINTS:
                continue
            shared.sort()
            r = _pearson([a_map[p] for p in shared], [b_map[p] for p in shared])
            if abs(r) >= _CORR_THRESHOLD:
                direction = "together" if r > 0 else "inversely"
                out.append(
                    DetectedInsight(
                        metric_key=a_s.metric_key,
                        related_metric_key=b_s.metric_key,
                        kind="correlation",
                        severity="info",
                        headline=(
                            f"{a_s.display_name or a_s.metric_key} and "
                            f"{b_s.display_name or b_s.metric_key} move {direction}"
                        ),
                        detail=(
                            f"Across {len(shared)} shared periods the two metrics have a "
                            f"{'positive' if r > 0 else 'negative'} correlation of {r:.2f}. "
                            f"Correlation is not causation — treat this as a lead to explore."
                        ),
                        score=abs(r),
                        delta_pct=r,
                    )
                )
    return out


def detect_insights(request: Any) -> tuple[list[DetectedInsight], str]:
    """Run every detector over the request's series and return labelled signals."""
    sensitivity = request.sensitivity
    if not sensitivity or sensitivity <= 0:
        sensitivity = _DEFAULT_SENSITIVITY
    series_list = list(request.series)

    insights: list[DetectedInsight] = []
    for s in series_list:
        insights.extend(_analyse_series(s, sensitivity))
    insights.extend(_detect_correlations(series_list))

    # Most salient first (critical > warning > info, then by score).
    rank = {"critical": 0, "warning": 1, "info": 2}
    insights.sort(key=lambda d: (rank.get(d.severity, 3), -d.score))
    return insights, METHOD_VERSION
