package semantic

import (
	"fmt"
	"strings"
)

// Grain is a supported time-bucketing granularity for time-series resolution.
var validGrains = map[string]bool{
	"day": true, "week": true, "month": true, "quarter": true, "year": true,
}

// Request is a resolution request against a metric: optional group-by
// dimensions, an optional time grain + range, extra filters, ordering, and a
// row cap. Every column named here is validated against the Source.
type Request struct {
	GroupBy    []string // governed dimension columns to break the metric down by
	TimeGrain  string   // "" | day|week|month|quarter|year (requires a time column)
	TimeColumn string   // override the definition's time column
	From       any      // inclusive lower bound on the time column (bound param)
	To         any      // exclusive upper bound on the time column (bound param)
	Filters    []Filter // additional ad-hoc, governed filters
	OrderDesc  bool     // order by the metric value descending (else by period/group)
	Limit      int      // row cap (0 => DefaultLimit)
}

// DefaultLimit bounds a compiled query when the request sets no limit.
const DefaultLimit = 500

// Compiled is the result of compiling a metric: read-only SQL plus its bound
// parameters, and the output column names in order.
type Compiled struct {
	SQL     string
	Args    []any
	Columns []string
}

// params accumulates bound parameters and hands out $N placeholders, so no
// caller value is ever interpolated into SQL text.
type params struct{ args []any }

func (p *params) bind(v any) string {
	p.args = append(p.args, v)
	return fmt.Sprintf("$%d", len(p.args))
}

// Compile turns a governed definition into a bounded, read-only SQL query for
// the given source and request. It is deterministic: the same inputs always
// produce the same SQL, which is what makes a metric resolve identically across
// surfaces.
func Compile(def Definition, src Source, req Request) (Compiled, error) {
	if err := def.Validate(); err != nil {
		return Compiled{}, err
	}
	if src.Ref == "" {
		return Compiled{}, fmt.Errorf("%w: source has no table reference", ErrInvalidDefinition)
	}

	var p params
	var selectExprs, groupExprs []string
	var outCols []string

	// --- Time grain (period) --------------------------------------------
	timeCol := req.TimeColumn
	if timeCol == "" {
		timeCol = def.TimeColumn
	}
	if req.TimeGrain != "" {
		if !validGrains[req.TimeGrain] {
			return Compiled{}, fmt.Errorf("%w: unknown time grain %q", ErrInvalidDefinition, req.TimeGrain)
		}
		if timeCol == "" {
			return Compiled{}, fmt.Errorf("%w: time grain needs a time column", ErrInvalidDefinition)
		}
		if !src.HasColumn(timeCol) {
			return Compiled{}, fmt.Errorf("%w: time column %q", ErrUnknownColumn, timeCol)
		}
		periodExpr := fmt.Sprintf("date_trunc('%s', %s)::date", req.TimeGrain, quoteIdent(timeCol))
		selectExprs = append(selectExprs, periodExpr+" AS period")
		groupExprs = append(groupExprs, periodExpr)
		outCols = append(outCols, "period")
	}

	// --- Group-by dimensions --------------------------------------------
	for _, col := range req.GroupBy {
		if !src.HasColumn(col) {
			return Compiled{}, fmt.Errorf("%w: group-by %q", ErrUnknownColumn, col)
		}
		q := quoteIdent(col)
		selectExprs = append(selectExprs, q)
		groupExprs = append(groupExprs, q)
		outCols = append(outCols, col)
	}

	// --- The measure ----------------------------------------------------
	valueExpr, err := valueExpression(def, src, &p)
	if err != nil {
		return Compiled{}, err
	}
	selectExprs = append(selectExprs, valueExpr+" AS value")
	outCols = append(outCols, "value")

	// --- WHERE ----------------------------------------------------------
	var where []string
	metricWhere, err := compileFilters(def.Filters, src, &p)
	if err != nil {
		return Compiled{}, err
	}
	where = append(where, metricWhere...)

	reqWhere, err := compileFilters(req.Filters, src, &p)
	if err != nil {
		return Compiled{}, err
	}
	where = append(where, reqWhere...)

	if req.From != nil || req.To != nil {
		if timeCol == "" || !src.HasColumn(timeCol) {
			return Compiled{}, fmt.Errorf("%w: time range needs a valid time column", ErrInvalidDefinition)
		}
		if req.From != nil {
			where = append(where, fmt.Sprintf("%s >= %s", quoteIdent(timeCol), p.bind(req.From)))
		}
		if req.To != nil {
			where = append(where, fmt.Sprintf("%s < %s", quoteIdent(timeCol), p.bind(req.To)))
		}
	}

	// --- Assemble -------------------------------------------------------
	var b strings.Builder
	b.WriteString("SELECT ")
	b.WriteString(strings.Join(selectExprs, ", "))
	b.WriteString("\nFROM ")
	b.WriteString(src.Ref)
	if len(where) > 0 {
		b.WriteString("\nWHERE ")
		b.WriteString(strings.Join(where, " AND "))
	}
	if len(groupExprs) > 0 {
		b.WriteString("\nGROUP BY ")
		b.WriteString(strings.Join(groupExprs, ", "))
	}

	// Ordering: by value desc when asked (ranking), else by the natural keys.
	switch {
	case req.OrderDesc:
		b.WriteString("\nORDER BY value DESC NULLS LAST")
	case len(groupExprs) > 0:
		order := make([]string, len(groupExprs))
		copy(order, groupExprs)
		b.WriteString("\nORDER BY " + strings.Join(order, ", "))
	}

	limit := req.Limit
	if limit <= 0 || limit > DefaultLimit {
		limit = DefaultLimit
	}
	fmt.Fprintf(&b, "\nLIMIT %d", limit)

	return Compiled{SQL: b.String(), Args: p.args, Columns: outCols}, nil
}

// valueExpression builds the SQL for the metric's value, dispatching on simple
// aggregation vs. ratio.
func valueExpression(def Definition, src Source, p *params) (string, error) {
	if def.Aggregation == AggRatio {
		num, err := measureExpression(*def.Numerator, src, p)
		if err != nil {
			return "", err
		}
		den, err := measureExpression(*def.Denominator, src, p)
		if err != nil {
			return "", err
		}
		// Guard against divide-by-zero with NULLIF; the result is NULL, which the
		// caller presents as "no data" rather than an error.
		return fmt.Sprintf("(%s) / NULLIF((%s), 0)", num, den), nil
	}
	return measureExpression(Measure{
		Aggregation: def.Aggregation,
		Column:      def.Column,
	}, src, p)
}

// measureExpression builds an aggregate expression, applying any measure-local
// filters through an aggregate FILTER (WHERE ...) clause with bound parameters.
// Measure-local filters are what let a ratio count a subset on one side (e.g.
// returned orders / all orders) within a single scan.
func measureExpression(m Measure, src Source, p *params) (string, error) {
	var inner string
	switch m.Aggregation {
	case AggCount:
		inner = "COUNT(*)"
	case AggCountDistinct:
		if !src.HasColumn(m.Column) {
			return "", fmt.Errorf("%w: %q", ErrUnknownColumn, m.Column)
		}
		inner = fmt.Sprintf("COUNT(DISTINCT %s)", quoteIdent(m.Column))
	case AggSum, AggAvg, AggMin, AggMax:
		if !src.HasColumn(m.Column) {
			return "", fmt.Errorf("%w: %q", ErrUnknownColumn, m.Column)
		}
		fn := map[Aggregation]string{AggSum: "SUM", AggAvg: "AVG", AggMin: "MIN", AggMax: "MAX"}[m.Aggregation]
		inner = fmt.Sprintf("%s(%s)", fn, quoteIdent(m.Column))
	default:
		return "", fmt.Errorf("%w: aggregation %q", ErrInvalidDefinition, m.Aggregation)
	}

	if len(m.Filters) == 0 {
		return inner, nil
	}
	preds, err := compileFilters(m.Filters, src, p)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s FILTER (WHERE %s)", inner, strings.Join(preds, " AND ")), nil
}

// compileFilters turns governed filters into SQL predicates with bound params.
func compileFilters(filters []Filter, src Source, p *params) ([]string, error) {
	var out []string
	for _, f := range filters {
		if !src.HasColumn(f.Column) {
			return nil, fmt.Errorf("%w: filter column %q", ErrUnknownColumn, f.Column)
		}
		col := quoteIdent(f.Column)
		switch f.Op {
		case "is_null":
			out = append(out, col+" IS NULL")
		case "is_not_null":
			out = append(out, col+" IS NOT NULL")
		case "in", "not_in":
			vs, _ := f.Value.([]any)
			placeholders := make([]string, len(vs))
			for i, v := range vs {
				placeholders[i] = p.bind(v)
			}
			op := "IN"
			if f.Op == "not_in" {
				op = "NOT IN"
			}
			out = append(out, fmt.Sprintf("%s %s (%s)", col, op, strings.Join(placeholders, ", ")))
		case "like", "ilike":
			op := "LIKE"
			if f.Op == "ilike" {
				op = "ILIKE"
			}
			out = append(out, fmt.Sprintf("%s %s %s", col, op, p.bind(f.Value)))
		default: // = != < <= > >=
			out = append(out, fmt.Sprintf("%s %s %s", col, f.Op, p.bind(f.Value)))
		}
	}
	return out, nil
}
