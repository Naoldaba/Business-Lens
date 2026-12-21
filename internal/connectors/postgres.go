package connectors

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresConfig is the connection detail for a Postgres source. Password is the
// only secret; the rest is stored in clear for display.
type PostgresConfig struct {
	Host     string
	Port     int
	Database string
	Username string
	Password string
	SSLMode  string // disable | require | verify-ca | verify-full
}

// DSN builds a libpq-style connection URL. Read-only and timeout settings are
// applied at the pool level in NewPostgres, not here.
func (c PostgresConfig) DSN() string {
	sslMode := c.SSLMode
	if sslMode == "" {
		sslMode = "require"
	}
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.Username, c.Password),
		Host:   fmt.Sprintf("%s:%d", c.Host, c.Port),
		Path:   "/" + c.Database,
	}
	q := url.Values{}
	q.Set("sslmode", sslMode)
	u.RawQuery = q.Encode()
	return u.String()
}

// Postgres is a read-only connector to a PostgreSQL source.
type Postgres struct {
	pool   *pgxpool.Pool
	limits Limits
}

// NewPostgres opens a read-only connection pool to a Postgres source. Read-only
// is enforced at the driver level via default_transaction_read_only, and a
// statement_timeout caps every statement, so the source is provably read-only
// and bounded regardless of the SQL issued.
func NewPostgres(ctx context.Context, cfg PostgresConfig, lim Limits) (*Postgres, error) {
	lim = lim.withDefaults()

	poolCfg, err := pgxpool.ParseConfig(cfg.DSN())
	if err != nil {
		return nil, fmt.Errorf("connectors: parse dsn: %w", err)
	}
	// Belt-and-braces read-only + resource caps on every session in the pool.
	poolCfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	poolCfg.ConnConfig.RuntimeParams["statement_timeout"] = strconv.Itoa(int(lim.Timeout / time.Millisecond))
	poolCfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "30000"
	poolCfg.ConnConfig.RuntimeParams["application_name"] = "business_lens_ro"
	poolCfg.MaxConns = 4
	poolCfg.MaxConnLifetime = 30 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("connectors: open pool: %w", err)
	}
	return &Postgres{pool: pool, limits: lim}, nil
}

// Close releases the pool.
func (p *Postgres) Close() {
	if p.pool != nil {
		p.pool.Close()
	}
}

// TestConnection pings the source and confirms the session is read-only, so a
// misconfigured least-privilege credential is caught at connect time.
func (p *Postgres) TestConnection(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, p.limits.Timeout)
	defer cancel()
	if err := p.pool.Ping(ctx); err != nil {
		return fmt.Errorf("connectors: ping: %w", err)
	}
	var readOnly string
	if err := p.pool.QueryRow(ctx, `SHOW transaction_read_only`).Scan(&readOnly); err != nil {
		return fmt.Errorf("connectors: read-only check: %w", err)
	}
	if readOnly != "on" {
		return fmt.Errorf("connectors: connection is not read-only (transaction_read_only=%s)", readOnly)
	}
	return nil
}

// readTx runs fn inside an explicit read-only transaction.
func (p *Postgres) readTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("connectors: begin read tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	return fn(tx)
}

// RunQuery executes a read-only query under the given limits and returns at most
// lim.MaxRows rows, flagging truncation when more exist.
func (p *Postgres) RunQuery(ctx context.Context, sql string, args []any, lim Limits) (QueryResult, error) {
	lim = lim.withDefaults()
	ctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	defer cancel()

	start := time.Now()
	var res QueryResult
	err := p.readTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return fmt.Errorf("connectors: query: %w", err)
		}
		defer rows.Close()

		for _, fd := range rows.FieldDescriptions() {
			res.Columns = append(res.Columns, string(fd.Name))
		}
		for rows.Next() {
			if len(res.Rows) >= lim.MaxRows {
				res.Truncated = true
				break
			}
			vals, err := rows.Values()
			if err != nil {
				return fmt.Errorf("connectors: scan row: %w", err)
			}
			res.Rows = append(res.Rows, vals)
		}
		return rows.Err()
	})
	if err != nil {
		return QueryResult{}, err
	}
	res.Elapsed = time.Since(start).Milliseconds()
	return res, nil
}

// IntrospectSchema discovers user tables/views, their columns, primary keys,
// foreign-key relationships, and approximate row counts, across all non-system
// schemas.
func (p *Postgres) IntrospectSchema(ctx context.Context) (Schema, error) {
	ctx, cancel := context.WithTimeout(ctx, p.limits.Timeout)
	defer cancel()

	var schema Schema
	err := p.readTx(ctx, func(tx pgx.Tx) error {
		tables, index, err := introspectTables(ctx, tx)
		if err != nil {
			return err
		}
		if err := introspectColumns(ctx, tx, index); err != nil {
			return err
		}
		if err := introspectPrimaryKeys(ctx, tx, index); err != nil {
			return err
		}
		rels, err := introspectForeignKeys(ctx, tx)
		if err != nil {
			return err
		}
		schema.Tables = tables
		schema.Relationships = rels
		return nil
	})
	return schema, err
}

// tableKey identifies a table within the introspection pass.
type tableKey struct{ schema, name string }

// nonSystemSchemas returns a predicate excluding PostgreSQL's own schemas,
// qualified by the given table alias so it is unambiguous in multi-table joins.
func nonSystemSchemas(alias string) string {
	a := alias + "."
	return a + `table_schema NOT IN ('pg_catalog', 'information_schema') AND ` +
		a + `table_schema NOT LIKE 'pg_%'`
}

// introspectTables returns the base tables and views and an index from
// (schema, table) to the slice element, so later passes can attach columns.
func introspectTables(ctx context.Context, tx pgx.Tx) ([]Table, map[tableKey]*Table, error) {
	rows, err := tx.Query(ctx, `
		SELECT t.table_schema, t.table_name, t.table_type,
		       COALESCE(c.reltuples, -1)::bigint AS approx_rows
		FROM information_schema.tables t
		LEFT JOIN pg_catalog.pg_namespace n ON n.nspname = t.table_schema
		LEFT JOIN pg_catalog.pg_class c ON c.relname = t.table_name AND c.relnamespace = n.oid
		WHERE `+nonSystemSchemas("t")+`
		  AND t.table_type IN ('BASE TABLE', 'VIEW')
		ORDER BY t.table_schema, t.table_name`)
	if err != nil {
		return nil, nil, fmt.Errorf("connectors: list tables: %w", err)
	}
	defer rows.Close()

	var tables []Table
	for rows.Next() {
		var schemaName, name, tType string
		var approx int64
		if err := rows.Scan(&schemaName, &name, &tType, &approx); err != nil {
			return nil, nil, fmt.Errorf("connectors: scan table: %w", err)
		}
		kind := "table"
		if tType == "VIEW" {
			kind = "view"
		}
		tbl := Table{Schema: schemaName, Name: name, Kind: kind}
		if approx >= 0 && kind == "table" {
			rc := approx
			tbl.RowCount = &rc
		}
		tables = append(tables, tbl)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	index := make(map[tableKey]*Table, len(tables))
	for i := range tables {
		index[tableKey{tables[i].Schema, tables[i].Name}] = &tables[i]
	}
	return tables, index, nil
}

func introspectColumns(ctx context.Context, tx pgx.Tx, index map[tableKey]*Table) error {
	rows, err := tx.Query(ctx, `
		SELECT c.table_schema, c.table_name, c.column_name, c.ordinal_position,
		       c.data_type, c.is_nullable
		FROM information_schema.columns c
		WHERE `+nonSystemSchemas("c")+`
		ORDER BY c.table_schema, c.table_name, c.ordinal_position`)
	if err != nil {
		return fmt.Errorf("connectors: list columns: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var schemaName, tableName, colName, nullable, dataType string
		var ordinal int
		if err := rows.Scan(&schemaName, &tableName, &colName, &ordinal, &dataType, &nullable); err != nil {
			return fmt.Errorf("connectors: scan column: %w", err)
		}
		tbl, ok := index[tableKey{schemaName, tableName}]
		if !ok {
			continue
		}
		tbl.Columns = append(tbl.Columns, Column{
			Name:       colName,
			Ordinal:    ordinal,
			DataType:   NormalizePostgresType(dataType),
			SourceType: dataType,
			Nullable:   nullable == "YES",
		})
	}
	return rows.Err()
}

func introspectPrimaryKeys(ctx context.Context, tx pgx.Tx, index map[tableKey]*Table) error {
	rows, err := tx.Query(ctx, `
		SELECT tc.table_schema, tc.table_name, kcu.column_name
		FROM information_schema.table_constraints tc
		JOIN information_schema.key_column_usage kcu
		  ON kcu.constraint_name = tc.constraint_name
		 AND kcu.table_schema = tc.table_schema
		WHERE tc.constraint_type = 'PRIMARY KEY'
		  AND `+nonSystemSchemas("tc"))
	if err != nil {
		return fmt.Errorf("connectors: list primary keys: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var schemaName, tableName, colName string
		if err := rows.Scan(&schemaName, &tableName, &colName); err != nil {
			return fmt.Errorf("connectors: scan pk: %w", err)
		}
		tbl, ok := index[tableKey{schemaName, tableName}]
		if !ok {
			continue
		}
		for i := range tbl.Columns {
			if tbl.Columns[i].Name == colName {
				tbl.Columns[i].IsPrimaryKey = true
			}
		}
	}
	return rows.Err()
}

func introspectForeignKeys(ctx context.Context, tx pgx.Tx) ([]Relationship, error) {
	rows, err := tx.Query(ctx, `
		SELECT tc.constraint_name,
		       tc.table_schema, tc.table_name, kcu.column_name,
		       ccu.table_schema, ccu.table_name, ccu.column_name
		FROM information_schema.table_constraints tc
		JOIN information_schema.key_column_usage kcu
		  ON kcu.constraint_name = tc.constraint_name
		 AND kcu.table_schema = tc.table_schema
		JOIN information_schema.constraint_column_usage ccu
		  ON ccu.constraint_name = tc.constraint_name
		 AND ccu.table_schema = tc.table_schema
		WHERE tc.constraint_type = 'FOREIGN KEY'
		  AND `+nonSystemSchemas("tc"))
	if err != nil {
		return nil, fmt.Errorf("connectors: list foreign keys: %w", err)
	}
	defer rows.Close()

	var rels []Relationship
	for rows.Next() {
		var r Relationship
		if err := rows.Scan(&r.ConstraintName,
			&r.FromSchema, &r.FromTable, &r.FromColumn,
			&r.ToSchema, &r.ToTable, &r.ToColumn); err != nil {
			return nil, fmt.Errorf("connectors: scan fk: %w", err)
		}
		rels = append(rels, r)
	}
	return rels, rows.Err()
}
