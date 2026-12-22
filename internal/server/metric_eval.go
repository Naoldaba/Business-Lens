package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/business-lens/business-lens/internal/connectors"
	"github.com/business-lens/business-lens/internal/semantic"
	"github.com/business-lens/business-lens/internal/store"
)

// metricEvalRowLimit bounds every governed-metric resolution (dashboard tiles,
// alerts, weekly summaries). A scalar/time-series KPI never needs more.
const metricEvalRowLimit = 500

// metricReading is the executed result of resolving a governed metric through
// the semantic layer: the compiled read-only SQL, its columns, a bounded row
// sample, and — when the result is a single value — a numeric scalar. It is the
// shared currency of Phases 7–8: dashboard metric tiles, alert thresholds, and
// weekly-summary figures all resolve to a metricReading so a metric means one
// thing everywhere (spec §10).
type metricReading struct {
	MetricID    string
	MetricKey   string
	DisplayName string
	SourceID    string
	SQL         string
	Columns     []string
	Rows        []map[string]any
	Scalar      *float64
	Format      string
	Unit        string
}

// resolveMetric compiles a metric to read-only SQL for the given request (a bare
// Request → a scalar; a TimeGrain → a time series; a GroupBy → a breakdown) and
// executes it against the metric's source under the caller's tenant scope.
// Business rows are produced here in the Go plane. Nothing is invented: a metric
// that does not resolve returns an error the caller surfaces honestly (spec §10).
func (s *Server) resolveMetric(ctx context.Context, orgID, actorUserID, metricID string, req semantic.Request) (metricReading, error) {
	res, err := s.store.MetricResolutionByID(ctx, orgID, actorUserID, metricID)
	if err != nil {
		return metricReading{}, err
	}

	var def semantic.Definition
	if err := json.Unmarshal(res.Metric.Definition, &def); err != nil {
		return metricReading{}, fmt.Errorf("decode metric definition: %w", err)
	}

	reading := metricReading{
		MetricID:    res.Metric.ID,
		MetricKey:   res.Metric.MetricKey,
		DisplayName: res.Metric.DisplayName,
		SourceID:    res.Metric.SourceID,
		Format:      def.Format,
		Unit:        def.Unit,
	}

	isFile := res.DatasetKind == "file"

	// The source reference the compiled SQL uses: a quoted schema.table for a
	// database dataset, or a safe CTE alias for an imported file.
	alias := "m_source"
	src := semantic.Source{Columns: res.Columns}
	if isFile {
		src.Ref = alias
	} else {
		src.Ref = sourceRef(res)
	}

	if req.Limit <= 0 {
		req.Limit = metricEvalRowLimit
	}
	compiled, err := semantic.Compile(def, src, req)
	if err != nil {
		return metricReading{}, err
	}
	reading.SQL = compiled.SQL

	var cols []string
	var rows [][]any
	if isFile {
		cols, rows, err = s.runFileMetric(ctx, orgID, actorUserID, alias, res, compiled)
	} else {
		cols, rows, err = s.runPostgresMetric(ctx, orgID, actorUserID, reading.SourceID, compiled)
	}
	if err != nil {
		return metricReading{}, err
	}

	reading.Columns = cols
	reading.Rows = sanitizeRows(cols, rows)
	// Derive the scalar from the sanitized rows, not the raw driver values: a
	// numeric column comes back from pgx as pgtype.Numeric, which toFloat cannot
	// parse directly, whereas sanitizeRows has already normalized it to a JSON
	// number. Computing the scalar here keeps KPI tiles, alert thresholds, and
	// weekly-summary figures resolving to a real value rather than nil.
	reading.Scalar = scalarValue(cols, reading.Rows)
	return reading, nil
}

// runFileMetric executes a compiled metric over an imported file by materializing
// its dataset_rows as a CTE bound to the metric's dataset id, then running the
// combined query read-only on the app database under the tenant scope.
func (s *Server) runFileMetric(ctx context.Context, orgID, actorUserID, alias string,
	res store.MetricResolution, compiled semantic.Compiled) ([]string, [][]any, error) {

	cols := make([]store.DatasetColumn, 0, len(res.Columns))
	for name, dt := range res.Columns {
		cols = append(cols, store.DatasetColumn{Name: name, DataType: dt})
	}
	args := append([]any{}, compiled.Args...)
	args = append(args, res.Metric.DatasetID)
	cte := fileCTE(alias, cols, len(args))
	combined := combineFileQuery(compiled.SQL, []string{cte})

	c, r, _, _, err := s.store.RunReadQuery(ctx, orgID, actorUserID, combined, args, metricEvalRowLimit)
	return c, r, err
}

// runPostgresMetric executes a compiled metric against the external read-only
// Postgres connector, decrypting the source's stored credentials.
func (s *Server) runPostgresMetric(ctx context.Context, orgID, actorUserID, sourceID string,
	compiled semantic.Compiled) ([]string, [][]any, error) {

	if s.cipher == nil {
		return nil, nil, errors.New("credential encryption is not configured")
	}
	detail, err := s.store.DataSourceByID(ctx, orgID, actorUserID, sourceID)
	if err != nil {
		return nil, nil, fmt.Errorf("load source: %w", err)
	}
	password, err := s.decryptPGCredentials(ctx, orgID, actorUserID, sourceID)
	if err != nil {
		return nil, nil, fmt.Errorf("load credentials: %w", err)
	}
	conn, err := connectors.NewPostgres(ctx, connectors.PostgresConfig{
		Host: detail.Source.Host, Port: detail.Source.Port, Database: detail.Source.Database,
		Username: detail.Source.DBUsername, Password: password, SSLMode: detail.Source.SSLMode,
	}, connectors.Limits{MaxRows: metricEvalRowLimit})
	if err != nil {
		return nil, nil, fmt.Errorf("connect: %w", err)
	}
	defer conn.Close()

	out, err := conn.RunQuery(ctx, compiled.SQL, compiled.Args, connectors.Limits{MaxRows: metricEvalRowLimit})
	if err != nil {
		return nil, nil, err
	}
	return out.Columns, out.Rows, nil
}

// scalarValue extracts a single numeric value from a one-row, sanitized result that
// has a "value" column (the shape semantic.Compile produces for an ungrouped
// metric). It reads the sanitized rows (JSON-normalized numbers), so a driver
// numeric type never defeats the parse.
func scalarValue(cols []string, rows []map[string]any) *float64 {
	if len(rows) != 1 {
		return nil
	}
	col := ""
	for _, c := range cols {
		if c == "value" {
			col = c
		}
	}
	if col == "" {
		return nil
	}
	if v, ok := toFloat(rows[0][col]); ok {
		return &v
	}
	return nil
}

// toFloat coerces a driver value (numeric, int, float, pgtype) to a float64.
func toFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case nil:
		return 0, false
	case float64:
		return t, true
	case float32:
		return float64(t), true
	case int:
		return float64(t), true
	case int32:
		return float64(t), true
	case int64:
		return float64(t), true
	case uint32:
		return float64(t), true
	case uint64:
		return float64(t), true
	case string:
		f, err := strconv.ParseFloat(t, 64)
		return f, err == nil
	default:
		// pgtype.Numeric and similar marshal to a JSON number; parse their string.
		f, err := strconv.ParseFloat(fmt.Sprint(t), 64)
		return f, err == nil
	}
}
