"""Tests for the Phase 4 NL→SQL servicer in offline (stub) mode.

These run without a network or API key: the heuristic planner must ask for
clarification on ambiguous input and otherwise produce safe, bounded SQL.
"""

from __future__ import annotations

from app.config import Settings
from app.pb import ai_pb2
from app.providers import build_provider
from app.service import AIServicer


def _servicer() -> AIServicer:
    settings = Settings(anthropic_api_key="")  # stub mode
    return AIServicer(settings, build_provider(settings))


def _orders_dataset() -> ai_pb2.DatasetContext:
    return ai_pb2.DatasetContext(
        name='"public"."orders"',
        qualified_name="public.orders",
        kind="table",
        row_count=1000,
        columns=[
            ai_pb2.ColumnContext(name="id", data_type="integer", is_primary_key=True),
            ai_pb2.ColumnContext(name="amount", data_type="number"),
            ai_pb2.ColumnContext(name="region", data_type="text"),
            ai_pb2.ColumnContext(name="status", data_type="text"),
        ],
    )


def test_count_question_builds_aggregate() -> None:
    req = ai_pb2.GenerateQueryRequest(
        question="how many orders are there?",
        dialect="postgres",
        datasets=[_orders_dataset()],
        row_limit=500,
    )
    resp = _servicer().GenerateQuery(req, None)
    assert not resp.needs_clarification
    assert "COUNT(*)" in resp.sql
    assert resp.provider == "stub"
    assert resp.prompt_version


def test_group_by_builds_breakdown() -> None:
    req = ai_pb2.GenerateQueryRequest(
        question="total amount by region",
        datasets=[_orders_dataset()],
        row_limit=500,
    )
    resp = _servicer().GenerateQuery(req, None)
    assert not resp.needs_clarification
    assert 'SUM("amount")' in resp.sql
    assert 'GROUP BY "region"' in resp.sql
    assert resp.chart_type == "bar"


def test_ambiguous_dataset_asks_clarification() -> None:
    other = ai_pb2.DatasetContext(
        name='"public"."returns"',
        qualified_name="public.returns",
        kind="table",
        columns=[ai_pb2.ColumnContext(name="id", data_type="integer")],
    )
    req = ai_pb2.GenerateQueryRequest(
        question="show me everything",
        datasets=[_orders_dataset(), other],
    )
    resp = _servicer().GenerateQuery(req, None)
    assert resp.needs_clarification
    assert resp.clarification


def test_governed_metric_is_preferred() -> None:
    req = ai_pb2.GenerateQueryRequest(
        question="what is our net return rate?",
        datasets=[_orders_dataset()],
        metrics=[
            ai_pb2.MetricContext(
                key="net_return_rate",
                display_name="Net Return Rate",
                compiled_sql="SELECT COUNT(*) FILTER (WHERE status = 'returned') "
                "/ NULLIF(COUNT(*), 0) AS value FROM orders LIMIT 500",
                synonyms=["return rate"],
            )
        ],
    )
    resp = _servicer().GenerateQuery(req, None)
    assert not resp.needs_clarification
    assert resp.metrics_used == ["net_return_rate"]
    assert "FILTER" in resp.sql


def test_empty_question_clarifies() -> None:
    req = ai_pb2.GenerateQueryRequest(question="", datasets=[_orders_dataset()])
    resp = _servicer().GenerateQuery(req, None)
    assert resp.needs_clarification
