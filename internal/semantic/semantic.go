// Package semantic is the governed metric engine (docs/implementation_plan.md
// Phase 3; spec §3.D, §6). A metric is defined once, in a versioned definition
// language, and compiled to read-only SQL here — identically for every surface
// that resolves it (the analyst, dashboards, reports). This is what makes
// "one meaning per metric" (spec §10) true in practice: no surface hand-writes a
// metric's formula; they all call Compile.
//
// Safety is structural, not incidental: Compile never interpolates a caller's
// value into SQL (every value becomes a bound parameter), and every column
// identifier is checked against the base dataset's known columns before it is
// quoted into the query. An unknown column is an error, not a silent string.
package semantic

import (
	"errors"
	"fmt"
	"strings"
)

// Aggregation is how a metric reduces its measure to a single number.
type Aggregation string

const (
	AggSum           Aggregation = "sum"
	AggAvg           Aggregation = "avg"
	AggCount         Aggregation = "count"
	AggCountDistinct Aggregation = "count_distinct"
	AggMin           Aggregation = "min"
	AggMax           Aggregation = "max"
	// AggRatio divides one measure by another (e.g. returns / orders). Both
	// sides are governed measures with their own optional filters.
	AggRatio Aggregation = "ratio"
)

func (a Aggregation) valid() bool {
	switch a {
	case AggSum, AggAvg, AggCount, AggCountDistinct, AggMin, AggMax, AggRatio:
		return true
	default:
		return false
	}
}

// needsColumn reports whether the aggregation operates on a specific column
// (everything except count(*)).
func (a Aggregation) needsColumn() bool {
	return a != AggCount
}

// Filter is a governed, parameterized predicate. Value is bound, never inlined.
type Filter struct {
	Column string `json:"column"`
	Op     string `json:"op"`              // = != < <= > >= in not_in like is_null is_not_null
	Value  any    `json:"value,omitempty"` // scalar, or []any for in/not_in
}

// Measure is one aggregation over a column with optional measure-local filters.
// It is the building block of a ratio's numerator and denominator.
type Measure struct {
	Aggregation Aggregation `json:"aggregation"`
	Column      string      `json:"column,omitempty"`
	Filters     []Filter    `json:"filters,omitempty"`
}

// Definition is the governed metric definition language (stored as JSONB in
// metric_versions.definition). It describes how to compute the metric from its
// base dataset; the base dataset itself (and thus the table reference) is
// resolved by the store and supplied to Compile as a Source.
type Definition struct {
	Aggregation Aggregation `json:"aggregation"`
	Column      string      `json:"column,omitempty"`
	// Numerator/Denominator are required when Aggregation == ratio.
	Numerator   *Measure `json:"numerator,omitempty"`
	Denominator *Measure `json:"denominator,omitempty"`
	// Filters scope the whole metric (e.g. status = 'completed').
	Filters []Filter `json:"filters,omitempty"`
	// TimeColumn, when set, is the default column for time-grain and
	// period-comparison queries.
	TimeColumn string `json:"time_column,omitempty"`
	// Presentation hints (not used in SQL): currency|percent|number|integer.
	Format string `json:"format,omitempty"`
	Unit   string `json:"unit,omitempty"`
}

// Source is the resolved base dataset a metric is computed from: a SQL table
// reference (already safely quoted, or a CTE name) plus the set of known columns
// with their logical types, used to validate every identifier before it is used.
type Source struct {
	Ref     string            // e.g. `"public"."orders"` or a CTE name like orders
	Columns map[string]string // column name -> logical type (connectors.Type*)
}

// HasColumn reports whether name is a known column of the source.
func (s Source) HasColumn(name string) bool {
	_, ok := s.Columns[name]
	return ok
}

var (
	// ErrInvalidDefinition is returned when a definition is structurally invalid.
	ErrInvalidDefinition = errors.New("semantic: invalid metric definition")
	// ErrUnknownColumn is returned when a definition or request references a
	// column the base dataset does not have.
	ErrUnknownColumn = errors.New("semantic: unknown column")
)

// validOps is the closed set of filter operators Compile accepts.
var validOps = map[string]bool{
	"=": true, "!=": true, "<": true, "<=": true, ">": true, ">=": true,
	"in": true, "not_in": true, "like": true, "ilike": true,
	"is_null": true, "is_not_null": true,
}

// Validate checks a definition in isolation (shape and operators). Column
// existence against a specific dataset is checked in Compile, where the Source
// is known. Validate is used at metric-create/update time to reject malformed
// definitions early.
func (d Definition) Validate() error {
	if !d.Aggregation.valid() {
		return fmt.Errorf("%w: unknown aggregation %q", ErrInvalidDefinition, d.Aggregation)
	}
	if d.Aggregation == AggRatio {
		if d.Numerator == nil || d.Denominator == nil {
			return fmt.Errorf("%w: ratio requires numerator and denominator", ErrInvalidDefinition)
		}
		if err := d.Numerator.validate(); err != nil {
			return err
		}
		if err := d.Denominator.validate(); err != nil {
			return err
		}
	} else {
		if d.Aggregation.needsColumn() && strings.TrimSpace(d.Column) == "" {
			return fmt.Errorf("%w: %s requires a column", ErrInvalidDefinition, d.Aggregation)
		}
		if d.Numerator != nil || d.Denominator != nil {
			return fmt.Errorf("%w: numerator/denominator only valid for ratio", ErrInvalidDefinition)
		}
	}
	for _, f := range d.Filters {
		if err := f.validate(); err != nil {
			return err
		}
	}
	return nil
}

func (m *Measure) validate() error {
	if m == nil {
		return fmt.Errorf("%w: missing measure", ErrInvalidDefinition)
	}
	if !m.Aggregation.valid() || m.Aggregation == AggRatio {
		return fmt.Errorf("%w: measure aggregation %q is not a simple aggregation", ErrInvalidDefinition, m.Aggregation)
	}
	if m.Aggregation.needsColumn() && strings.TrimSpace(m.Column) == "" {
		return fmt.Errorf("%w: measure %s requires a column", ErrInvalidDefinition, m.Aggregation)
	}
	for _, f := range m.Filters {
		if err := f.validate(); err != nil {
			return err
		}
	}
	return nil
}

func (f Filter) validate() error {
	if strings.TrimSpace(f.Column) == "" {
		return fmt.Errorf("%w: filter missing column", ErrInvalidDefinition)
	}
	if !validOps[f.Op] {
		return fmt.Errorf("%w: unknown filter operator %q", ErrInvalidDefinition, f.Op)
	}
	switch f.Op {
	case "in", "not_in":
		vs, ok := f.Value.([]any)
		if !ok || len(vs) == 0 {
			return fmt.Errorf("%w: %s filter needs a non-empty list value", ErrInvalidDefinition, f.Op)
		}
	case "is_null", "is_not_null":
		// no value
	default:
		if f.Value == nil {
			return fmt.Errorf("%w: %s filter needs a value", ErrInvalidDefinition, f.Op)
		}
	}
	return nil
}

// quoteIdent double-quotes a SQL identifier, escaping embedded quotes. Column
// names reach this only after being validated against a Source's known columns,
// but it quotes defensively regardless.
func quoteIdent(ident string) string {
	return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
}
