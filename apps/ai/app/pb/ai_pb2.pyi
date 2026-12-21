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
