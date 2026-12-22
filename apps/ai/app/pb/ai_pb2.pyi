from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class PingRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class PingResponse(_message.Message):
    __slots__ = ("service", "status", "model", "mode")
    SERVICE_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    MODEL_FIELD_NUMBER: _ClassVar[int]
    MODE_FIELD_NUMBER: _ClassVar[int]
    service: str
    status: str
    model: str
    mode: str
    def __init__(self, service: _Optional[str] = ..., status: _Optional[str] = ..., model: _Optional[str] = ..., mode: _Optional[str] = ...) -> None: ...

class ColumnContext(_message.Message):
    __slots__ = ("name", "data_type", "description", "is_primary_key", "sample_values")
    NAME_FIELD_NUMBER: _ClassVar[int]
    DATA_TYPE_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    IS_PRIMARY_KEY_FIELD_NUMBER: _ClassVar[int]
    SAMPLE_VALUES_FIELD_NUMBER: _ClassVar[int]
    name: str
    data_type: str
    description: str
    is_primary_key: bool
    sample_values: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, name: _Optional[str] = ..., data_type: _Optional[str] = ..., description: _Optional[str] = ..., is_primary_key: _Optional[bool] = ..., sample_values: _Optional[_Iterable[str]] = ...) -> None: ...

class DatasetContext(_message.Message):
    __slots__ = ("id", "name", "qualified_name", "kind", "row_count", "description", "columns")
    ID_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    QUALIFIED_NAME_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    ROW_COUNT_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    COLUMNS_FIELD_NUMBER: _ClassVar[int]
    id: str
    name: str
    qualified_name: str
    kind: str
    row_count: int
    description: str
    columns: _containers.RepeatedCompositeFieldContainer[ColumnContext]
    def __init__(self, id: _Optional[str] = ..., name: _Optional[str] = ..., qualified_name: _Optional[str] = ..., kind: _Optional[str] = ..., row_count: _Optional[int] = ..., description: _Optional[str] = ..., columns: _Optional[_Iterable[_Union[ColumnContext, _Mapping]]] = ...) -> None: ...

class RelationshipContext(_message.Message):
    __slots__ = ("from_table", "from_column", "to_table", "to_column")
    FROM_TABLE_FIELD_NUMBER: _ClassVar[int]
    FROM_COLUMN_FIELD_NUMBER: _ClassVar[int]
    TO_TABLE_FIELD_NUMBER: _ClassVar[int]
    TO_COLUMN_FIELD_NUMBER: _ClassVar[int]
    from_table: str
    from_column: str
    to_table: str
    to_column: str
    def __init__(self, from_table: _Optional[str] = ..., from_column: _Optional[str] = ..., to_table: _Optional[str] = ..., to_column: _Optional[str] = ...) -> None: ...

class MetricContext(_message.Message):
    __slots__ = ("key", "display_name", "description", "compiled_sql", "synonyms", "dataset")
    KEY_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    COMPILED_SQL_FIELD_NUMBER: _ClassVar[int]
    SYNONYMS_FIELD_NUMBER: _ClassVar[int]
    DATASET_FIELD_NUMBER: _ClassVar[int]
    key: str
    display_name: str
    description: str
    compiled_sql: str
    synonyms: _containers.RepeatedScalarFieldContainer[str]
    dataset: str
    def __init__(self, key: _Optional[str] = ..., display_name: _Optional[str] = ..., description: _Optional[str] = ..., compiled_sql: _Optional[str] = ..., synonyms: _Optional[_Iterable[str]] = ..., dataset: _Optional[str] = ...) -> None: ...

class GenerateQueryRequest(_message.Message):
    __slots__ = ("question", "dialect", "datasets", "relationships", "metrics", "row_limit", "prior_question", "prior_sql")
    QUESTION_FIELD_NUMBER: _ClassVar[int]
    DIALECT_FIELD_NUMBER: _ClassVar[int]
    DATASETS_FIELD_NUMBER: _ClassVar[int]
    RELATIONSHIPS_FIELD_NUMBER: _ClassVar[int]
    METRICS_FIELD_NUMBER: _ClassVar[int]
    ROW_LIMIT_FIELD_NUMBER: _ClassVar[int]
    PRIOR_QUESTION_FIELD_NUMBER: _ClassVar[int]
    PRIOR_SQL_FIELD_NUMBER: _ClassVar[int]
    question: str
    dialect: str
    datasets: _containers.RepeatedCompositeFieldContainer[DatasetContext]
    relationships: _containers.RepeatedCompositeFieldContainer[RelationshipContext]
    metrics: _containers.RepeatedCompositeFieldContainer[MetricContext]
    row_limit: int
    prior_question: str
    prior_sql: str
    def __init__(self, question: _Optional[str] = ..., dialect: _Optional[str] = ..., datasets: _Optional[_Iterable[_Union[DatasetContext, _Mapping]]] = ..., relationships: _Optional[_Iterable[_Union[RelationshipContext, _Mapping]]] = ..., metrics: _Optional[_Iterable[_Union[MetricContext, _Mapping]]] = ..., row_limit: _Optional[int] = ..., prior_question: _Optional[str] = ..., prior_sql: _Optional[str] = ...) -> None: ...

class ClarificationOption(_message.Message):
    __slots__ = ("label", "value")
    LABEL_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    label: str
    value: str
    def __init__(self, label: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...

class GenerateQueryResponse(_message.Message):
    __slots__ = ("needs_clarification", "clarification", "options", "sql", "title", "explanation", "assumptions", "metrics_used", "chart_type", "provider", "prompt_version")
    NEEDS_CLARIFICATION_FIELD_NUMBER: _ClassVar[int]
    CLARIFICATION_FIELD_NUMBER: _ClassVar[int]
    OPTIONS_FIELD_NUMBER: _ClassVar[int]
    SQL_FIELD_NUMBER: _ClassVar[int]
    TITLE_FIELD_NUMBER: _ClassVar[int]
    EXPLANATION_FIELD_NUMBER: _ClassVar[int]
    ASSUMPTIONS_FIELD_NUMBER: _ClassVar[int]
    METRICS_USED_FIELD_NUMBER: _ClassVar[int]
    CHART_TYPE_FIELD_NUMBER: _ClassVar[int]
    PROVIDER_FIELD_NUMBER: _ClassVar[int]
    PROMPT_VERSION_FIELD_NUMBER: _ClassVar[int]
    needs_clarification: bool
    clarification: str
    options: _containers.RepeatedCompositeFieldContainer[ClarificationOption]
    sql: str
    title: str
    explanation: str
    assumptions: _containers.RepeatedScalarFieldContainer[str]
    metrics_used: _containers.RepeatedScalarFieldContainer[str]
    chart_type: str
    provider: str
    prompt_version: str
    def __init__(self, needs_clarification: _Optional[bool] = ..., clarification: _Optional[str] = ..., options: _Optional[_Iterable[_Union[ClarificationOption, _Mapping]]] = ..., sql: _Optional[str] = ..., title: _Optional[str] = ..., explanation: _Optional[str] = ..., assumptions: _Optional[_Iterable[str]] = ..., metrics_used: _Optional[_Iterable[str]] = ..., chart_type: _Optional[str] = ..., provider: _Optional[str] = ..., prompt_version: _Optional[str] = ...) -> None: ...

class SeriesPoint(_message.Message):
    __slots__ = ("period", "value")
    PERIOD_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    period: str
    value: float
    def __init__(self, period: _Optional[str] = ..., value: _Optional[float] = ...) -> None: ...

class MetricSeries(_message.Message):
    __slots__ = ("metric_key", "display_name", "format", "unit", "grain", "points", "has_target", "target", "target_comparison")
    METRIC_KEY_FIELD_NUMBER: _ClassVar[int]
    DISPLAY_NAME_FIELD_NUMBER: _ClassVar[int]
    FORMAT_FIELD_NUMBER: _ClassVar[int]
    UNIT_FIELD_NUMBER: _ClassVar[int]
    GRAIN_FIELD_NUMBER: _ClassVar[int]
    POINTS_FIELD_NUMBER: _ClassVar[int]
    HAS_TARGET_FIELD_NUMBER: _ClassVar[int]
    TARGET_FIELD_NUMBER: _ClassVar[int]
    TARGET_COMPARISON_FIELD_NUMBER: _ClassVar[int]
    metric_key: str
    display_name: str
    format: str
    unit: str
    grain: str
    points: _containers.RepeatedCompositeFieldContainer[SeriesPoint]
    has_target: bool
    target: float
    target_comparison: str
    def __init__(self, metric_key: _Optional[str] = ..., display_name: _Optional[str] = ..., format: _Optional[str] = ..., unit: _Optional[str] = ..., grain: _Optional[str] = ..., points: _Optional[_Iterable[_Union[SeriesPoint, _Mapping]]] = ..., has_target: _Optional[bool] = ..., target: _Optional[float] = ..., target_comparison: _Optional[str] = ...) -> None: ...

class DetectInsightsRequest(_message.Message):
    __slots__ = ("series", "sensitivity")
    SERIES_FIELD_NUMBER: _ClassVar[int]
    SENSITIVITY_FIELD_NUMBER: _ClassVar[int]
    series: _containers.RepeatedCompositeFieldContainer[MetricSeries]
    sensitivity: float
    def __init__(self, series: _Optional[_Iterable[_Union[MetricSeries, _Mapping]]] = ..., sensitivity: _Optional[float] = ...) -> None: ...

class DetectedInsight(_message.Message):
    __slots__ = ("metric_key", "kind", "severity", "headline", "detail", "is_hypothesis", "value", "baseline", "delta_pct", "score", "period", "related_metric_key")
    METRIC_KEY_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    SEVERITY_FIELD_NUMBER: _ClassVar[int]
    HEADLINE_FIELD_NUMBER: _ClassVar[int]
    DETAIL_FIELD_NUMBER: _ClassVar[int]
    IS_HYPOTHESIS_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    BASELINE_FIELD_NUMBER: _ClassVar[int]
    DELTA_PCT_FIELD_NUMBER: _ClassVar[int]
    SCORE_FIELD_NUMBER: _ClassVar[int]
    PERIOD_FIELD_NUMBER: _ClassVar[int]
    RELATED_METRIC_KEY_FIELD_NUMBER: _ClassVar[int]
    metric_key: str
    kind: str
    severity: str
    headline: str
    detail: str
    is_hypothesis: bool
    value: float
    baseline: float
    delta_pct: float
    score: float
    period: str
    related_metric_key: str
    def __init__(self, metric_key: _Optional[str] = ..., kind: _Optional[str] = ..., severity: _Optional[str] = ..., headline: _Optional[str] = ..., detail: _Optional[str] = ..., is_hypothesis: _Optional[bool] = ..., value: _Optional[float] = ..., baseline: _Optional[float] = ..., delta_pct: _Optional[float] = ..., score: _Optional[float] = ..., period: _Optional[str] = ..., related_metric_key: _Optional[str] = ...) -> None: ...

class DetectInsightsResponse(_message.Message):
    __slots__ = ("insights", "method_version")
    INSIGHTS_FIELD_NUMBER: _ClassVar[int]
    METHOD_VERSION_FIELD_NUMBER: _ClassVar[int]
    insights: _containers.RepeatedCompositeFieldContainer[DetectedInsight]
    method_version: str
    def __init__(self, insights: _Optional[_Iterable[_Union[DetectedInsight, _Mapping]]] = ..., method_version: _Optional[str] = ...) -> None: ...

class ForecastRequest(_message.Message):
    __slots__ = ("series", "horizon", "confidence", "adjustment_pct")
    SERIES_FIELD_NUMBER: _ClassVar[int]
    HORIZON_FIELD_NUMBER: _ClassVar[int]
    CONFIDENCE_FIELD_NUMBER: _ClassVar[int]
    ADJUSTMENT_PCT_FIELD_NUMBER: _ClassVar[int]
    series: MetricSeries
    horizon: int
    confidence: float
    adjustment_pct: float
    def __init__(self, series: _Optional[_Union[MetricSeries, _Mapping]] = ..., horizon: _Optional[int] = ..., confidence: _Optional[float] = ..., adjustment_pct: _Optional[float] = ...) -> None: ...

class ForecastPoint(_message.Message):
    __slots__ = ("period", "expected", "lower", "upper", "best", "worst")
    PERIOD_FIELD_NUMBER: _ClassVar[int]
    EXPECTED_FIELD_NUMBER: _ClassVar[int]
    LOWER_FIELD_NUMBER: _ClassVar[int]
    UPPER_FIELD_NUMBER: _ClassVar[int]
    BEST_FIELD_NUMBER: _ClassVar[int]
    WORST_FIELD_NUMBER: _ClassVar[int]
    period: str
    expected: float
    lower: float
    upper: float
    best: float
    worst: float
    def __init__(self, period: _Optional[str] = ..., expected: _Optional[float] = ..., lower: _Optional[float] = ..., upper: _Optional[float] = ..., best: _Optional[float] = ..., worst: _Optional[float] = ...) -> None: ...

class ForecastScenario(_message.Message):
    __slots__ = ("name", "total", "final", "note")
    NAME_FIELD_NUMBER: _ClassVar[int]
    TOTAL_FIELD_NUMBER: _ClassVar[int]
    FINAL_FIELD_NUMBER: _ClassVar[int]
    NOTE_FIELD_NUMBER: _ClassVar[int]
    name: str
    total: float
    final: float
    note: str
    def __init__(self, name: _Optional[str] = ..., total: _Optional[float] = ..., final: _Optional[float] = ..., note: _Optional[str] = ...) -> None: ...

class ForecastResponse(_message.Message):
    __slots__ = ("metric_key", "ok", "reason", "points", "scenarios", "assumptions", "method", "backtest_mape", "backtest_points", "method_version")
    METRIC_KEY_FIELD_NUMBER: _ClassVar[int]
    OK_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    POINTS_FIELD_NUMBER: _ClassVar[int]
    SCENARIOS_FIELD_NUMBER: _ClassVar[int]
    ASSUMPTIONS_FIELD_NUMBER: _ClassVar[int]
    METHOD_FIELD_NUMBER: _ClassVar[int]
    BACKTEST_MAPE_FIELD_NUMBER: _ClassVar[int]
    BACKTEST_POINTS_FIELD_NUMBER: _ClassVar[int]
    METHOD_VERSION_FIELD_NUMBER: _ClassVar[int]
    metric_key: str
    ok: bool
    reason: str
    points: _containers.RepeatedCompositeFieldContainer[ForecastPoint]
    scenarios: _containers.RepeatedCompositeFieldContainer[ForecastScenario]
    assumptions: _containers.RepeatedScalarFieldContainer[str]
    method: str
    backtest_mape: float
    backtest_points: int
    method_version: str
    def __init__(self, metric_key: _Optional[str] = ..., ok: _Optional[bool] = ..., reason: _Optional[str] = ..., points: _Optional[_Iterable[_Union[ForecastPoint, _Mapping]]] = ..., scenarios: _Optional[_Iterable[_Union[ForecastScenario, _Mapping]]] = ..., assumptions: _Optional[_Iterable[str]] = ..., method: _Optional[str] = ..., backtest_mape: _Optional[float] = ..., backtest_points: _Optional[int] = ..., method_version: _Optional[str] = ...) -> None: ...
