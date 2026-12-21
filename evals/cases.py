"""Curated NL→SQL evaluation cases and lightweight request shims.

The shims duck-type the gRPC request/dataset/column/metric messages the analyst
pipeline reads, so the harness runs without building protobufs or a server. Each
case states what a correct response looks like: a clarification, or SQL meeting
some structural checks. Grow this set as capabilities land (spec §9).
"""

from __future__ import annotations

from dataclasses import dataclass, field


@dataclass
class Column:
    name: str
    data_type: str
    is_primary_key: bool = False
    description: str = ""
    sample_values: list[str] = field(default_factory=list)


@dataclass
class Dataset:
    name: str
    qualified_name: str
    kind: str = "table"
    row_count: int = 0
    description: str = ""
    columns: list[Column] = field(default_factory=list)
    id: str = ""


@dataclass
class Metric:
    key: str
    display_name: str
    compiled_sql: str
    description: str = ""
    synonyms: list[str] = field(default_factory=list)
    dataset: str = ""


@dataclass
class Request:
    question: str
    datasets: list[Dataset]
    metrics: list[Metric] = field(default_factory=list)
    relationships: list = field(default_factory=list)
    dialect: str = "postgres"
    row_limit: int = 500
    prior_question: str = ""
    prior_sql: str = ""


@dataclass
class Case:
    id: str
    request: Request
    expect: str  # "sql" | "clarify"
    must_contain: list[str] = field(default_factory=list)
    note: str = ""


def _orders() -> Dataset:
    return Dataset(
        name='"public"."orders"',
        qualified_name="public.orders",
        kind="table",
        row_count=12000,
        columns=[
            Column("id", "integer", is_primary_key=True),
            Column("amount", "number"),
            Column("region", "text", sample_values=["US-East", "EU-Central"]),
            Column("status", "text", sample_values=["completed", "returned"]),
            Column("created_at", "timestamp"),
        ],
    )


def _customers() -> Dataset:
    return Dataset(
        name='"public"."customers"',
        qualified_name="public.customers",
        kind="table",
        row_count=800,
        columns=[
            Column("id", "integer", is_primary_key=True),
            Column("name", "text"),
            Column("tier", "text", sample_values=["gold", "silver"]),
        ],
    )


def _return_rate_metric() -> Metric:
    return Metric(
        key="net_return_rate",
        display_name="Net Return Rate",
        description="Share of orders that were returned.",
        synonyms=["return rate", "returns %"],
        dataset='"public"."orders"',
        compiled_sql=(
            "SELECT (COUNT(*) FILTER (WHERE \"status\" = $1)) / "
            "NULLIF((COUNT(*)), 0) AS value\nFROM \"public\".\"orders\"\nLIMIT 500"
        ),
    )


CASES: list[Case] = [
    Case(
        id="count_orders",
        request=Request("how many orders are there?", [_orders()]),
        expect="sql",
        must_contain=["COUNT(*)"],
    ),
    Case(
        id="total_amount",
        request=Request("what is the total amount?", [_orders()]),
        expect="sql",
        must_contain=["SUM(", "amount"],
    ),
    Case(
        id="total_by_region",
        request=Request("total amount by region", [_orders()]),
        expect="sql",
        must_contain=["SUM(", "GROUP BY", "region"],
    ),
    Case(
        id="average_amount",
        request=Request("average amount per order", [_orders()]),
        expect="sql",
        must_contain=["AVG("],
    ),
    Case(
        id="governed_metric",
        request=Request(
            "what is our return rate?", [_orders()], metrics=[_return_rate_metric()]
        ),
        expect="sql",
        must_contain=["FILTER"],
        note="should resolve the governed metric definition",
    ),
    Case(
        id="count_customers",
        request=Request("how many customers do we have?", [_orders(), _customers()]),
        expect="sql",
        must_contain=["COUNT(*)"],
    ),
    # Ambiguous: no dataset clearly indicated among several.
    Case(
        id="ambiguous_everything",
        request=Request("show me everything", [_orders(), _customers()]),
        expect="clarify",
    ),
    # Ambiguous: empty question.
    Case(
        id="empty_question",
        request=Request("", [_orders()]),
        expect="clarify",
    ),
    # No data connected.
    Case(
        id="no_data",
        request=Request("what were sales last quarter?", []),
        expect="clarify",
    ),
]
