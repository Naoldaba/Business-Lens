// Package connectors is the data-source abstraction for the Go data plane
// (docs/implementation_plan.md Phase 2; spec §3.A, §5.2–5.3). A Connector knows
// how to test a connection, introspect a source's schema, and run a bounded,
// read-only query. Business rows stay in this Go plane; the AI service never
// receives them except as a bounded sample passed back through the API.
//
// Read-only is a property of the connector, not a hope: the Postgres connector
// forces read-only transactions at the driver level (see postgres.go), so a
// write cannot be issued even by mistake. Every query is bounded by a row limit
// and a statement timeout.
package connectors

import (
	"context"
	"time"
)

// Kind identifies a connector implementation.
type Kind string

const (
	KindPostgres Kind = "postgres"
	KindFile     Kind = "file"
)

// Column is a discovered column of a dataset.
type Column struct {
	Name         string `json:"name"`
	Ordinal      int    `json:"ordinal"`
	DataType     string `json:"data_type"`   // normalized logical type (see LogicalType)
	SourceType   string `json:"source_type"` // raw database/inferred type
	Nullable     bool   `json:"nullable"`
	IsPrimaryKey bool   `json:"is_primary_key"`
}

// Table is a discovered table or view.
type Table struct {
	Schema   string   `json:"schema"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"` // "table" | "view"
	RowCount *int64   `json:"row_count,omitempty"`
	Columns  []Column `json:"columns"`
}

// Relationship is a discovered foreign-key relationship between two tables.
type Relationship struct {
	ConstraintName string `json:"constraint_name"`
	FromSchema     string `json:"from_schema"`
	FromTable      string `json:"from_table"`
	FromColumn     string `json:"from_column"`
	ToSchema       string `json:"to_schema"`
	ToTable        string `json:"to_table"`
	ToColumn       string `json:"to_column"`
}

// Schema is the full discovery result for a source.
type Schema struct {
	Tables        []Table        `json:"tables"`
	Relationships []Relationship `json:"relationships"`
}

// Limits bounds a query's resource use. Zero values fall back to defaults in
// the connector.
type Limits struct {
	MaxRows int
	Timeout time.Duration
}

// DefaultLimits are applied when a caller passes zero values.
var DefaultLimits = Limits{MaxRows: 500, Timeout: 15 * time.Second}

func (l Limits) withDefaults() Limits {
	if l.MaxRows <= 0 {
		l.MaxRows = DefaultLimits.MaxRows
	}
	if l.Timeout <= 0 {
		l.Timeout = DefaultLimits.Timeout
	}
	return l
}

// QueryResult is a bounded set of rows from a read-only query.
type QueryResult struct {
	Columns   []string `json:"columns"`
	Rows      [][]any  `json:"rows"`
	Elapsed   int64    `json:"elapsed_ms"`
	Truncated bool     `json:"truncated"` // true when MaxRows capped the result
}

// Connector is a read-only handle to a data source.
type Connector interface {
	// TestConnection verifies the source is reachable and usable.
	TestConnection(ctx context.Context) error
	// IntrospectSchema discovers tables, columns, keys, and relationships.
	IntrospectSchema(ctx context.Context) (Schema, error)
	// RunQuery executes a read-only query under the given limits.
	RunQuery(ctx context.Context, sql string, args []any, lim Limits) (QueryResult, error)
	// Close releases any pooled resources.
	Close()
}
