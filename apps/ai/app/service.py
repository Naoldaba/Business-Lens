"""gRPC servicer implementing the businesslens.v1.AIService contract.

Kept separate from the server bootstrap (app/server.py) so it can be unit-tested
by calling the method directly, without binding a socket.
"""

from __future__ import annotations

from typing import Any

from app.analyst import generate_query
from app.config import Settings
from app.forecasting import METHOD_VERSION, forecast_series
from app.insights import detect_insights
from app.pb import ai_pb2, ai_pb2_grpc
from app.providers import LLMProvider


class AIServicer(ai_pb2_grpc.AIServiceServicer):
    """Implements the AIService RPCs: Ping (Phase 0/1) and GenerateQuery (Phase 4)."""

    def __init__(self, settings: Settings, provider: LLMProvider) -> None:
        self._settings = settings
        self._provider = provider

    def Ping(self, request: Any, context: Any) -> Any:  # noqa: N802 (gRPC name)
        """Return the service identity and mode (live | stub)."""
        return ai_pb2.PingResponse(
            service="business-lens-ai",
            status="ok",
            model=self._provider.model,
            mode=self._settings.mode,
        )

    def GenerateQuery(self, request: Any, context: Any) -> Any:  # noqa: N802 (gRPC name)
        """Turn a natural-language question into a clarification or SQL plan.

        Business rows never reach here: the request carries schema/metric
        metadata only, and the response is a query string plus its explanation —
        the Go backend validates and executes it.
        """
        plan = generate_query(
            request,
            self._provider,
            live=self._settings.mode == "live",
        )
        return ai_pb2.GenerateQueryResponse(
            needs_clarification=plan.needs_clarification,
            clarification=plan.clarification,
            options=[
                ai_pb2.ClarificationOption(label=o["label"], value=o["value"])
                for o in plan.options
            ],
            sql=plan.sql,
            title=plan.title,
            explanation=plan.explanation,
            assumptions=list(plan.assumptions),
            metrics_used=list(plan.metrics_used),
            chart_type=plan.chart_type,
            provider=plan.provider,
            prompt_version=plan.prompt_version,
        )

    def DetectInsights(self, request: Any, context: Any) -> Any:  # noqa: N802 (gRPC name)
        """Surface statistical signals over aggregated governed-metric series.

        Detection is deterministic and offline: it needs no LLM and no business
        rows, only the computed series the Go plane sends. Every signal is a
        hypothesis, never a confirmed cause (spec §10).
        """
        insights, method_version = detect_insights(request)
        return ai_pb2.DetectInsightsResponse(
            method_version=method_version,
            insights=[
                ai_pb2.DetectedInsight(
                    metric_key=i.metric_key,
                    kind=i.kind,
                    severity=i.severity,
                    headline=i.headline,
                    detail=i.detail,
                    is_hypothesis=i.is_hypothesis,
                    value=i.value,
                    baseline=i.baseline,
                    delta_pct=i.delta_pct,
                    score=i.score,
                    period=i.period,
                    related_metric_key=i.related_metric_key,
                )
                for i in insights
            ],
        )

    def Forecast(self, request: Any, context: Any) -> Any:  # noqa: N802 (gRPC name)
        """Project a governed metric forward with a confidence range and scenarios.

        Deterministic and offline, like DetectInsights: it receives only the
        computed series, never business rows, and every projection is labelled an
        estimate with explicit assumptions — never a fact (spec §3.F, §10).
        """
        fc = forecast_series(request)
        return ai_pb2.ForecastResponse(
            metric_key=fc.metric_key,
            ok=fc.ok,
            reason=fc.reason,
            method=fc.method,
            backtest_mape=fc.backtest_mape,
            backtest_points=fc.backtest_points,
            method_version=METHOD_VERSION,
            assumptions=list(fc.assumptions),
            points=[
                ai_pb2.ForecastPoint(
                    period=p.period, expected=p.expected, lower=p.lower,
                    upper=p.upper, best=p.best, worst=p.worst,
                )
                for p in fc.points
            ],
            scenarios=[
                ai_pb2.ForecastScenario(
                    name=sc.name, total=sc.total, final=sc.final, note=sc.note,
                )
                for sc in fc.scenarios
            ],
        )
