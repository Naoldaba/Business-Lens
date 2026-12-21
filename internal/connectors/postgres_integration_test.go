package connectors_test

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/connectors"
)

// configFromEnv parses TEST_DATABASE_URL into a PostgresConfig, skipping the
// test when it is unset (matching the store integration tests' convention).
func configFromEnv(t *testing.T) (connectors.PostgresConfig, string) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping connector integration test")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	port := 5432
	if p := u.Port(); p != "" {
		port, _ = strconv.Atoi(p)
	}
	pw, _ := u.User.Password()
	ssl := u.Query().Get("sslmode")
	if ssl == "" {
		ssl = "disable"
	}
	return connectors.PostgresConfig{
		Host:     u.Hostname(),
		Port:     port,
		Database: strings.TrimPrefix(u.Path, "/"),
		Username: u.User.Username(),
		Password: pw,
		SSLMode:  ssl,
	}, dsn
}

func TestPostgresConnectorReadOnlyAndIntrospect(t *testing.T) {
	cfg, dsn := configFromEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Seed a probe table via a plain admin connection.
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("admin connect: %v", err)
	}
	defer admin.Close(ctx)
	_, _ = admin.Exec(ctx, `DROP TABLE IF EXISTS _ro_probe`)
	if _, err := admin.Exec(ctx, `
		CREATE TABLE _ro_probe (id int PRIMARY KEY, label text);
		INSERT INTO _ro_probe VALUES (1,'a'),(2,'b');`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	defer func() { _, _ = admin.Exec(context.Background(), `DROP TABLE IF EXISTS _ro_probe`) }()

	conn, err := connectors.NewPostgres(ctx, cfg, connectors.DefaultLimits)
	if err != nil {
		t.Fatalf("NewPostgres: %v", err)
	}
	defer conn.Close()

	if err := conn.TestConnection(ctx); err != nil {
		t.Fatalf("TestConnection: %v", err)
	}

	// Introspection finds the probe table, its PK, and column types.
	schema, err := conn.IntrospectSchema(ctx)
	if err != nil {
		t.Fatalf("IntrospectSchema: %v", err)
	}
	var found *connectors.Table
	for i := range schema.Tables {
		if schema.Tables[i].Name == "_ro_probe" {
			found = &schema.Tables[i]
		}
	}
	if found == nil {
		t.Fatal("probe table not discovered")
	}
	if len(found.Columns) != 2 {
		t.Fatalf("got %d columns, want 2", len(found.Columns))
	}
	var sawPK bool
	for _, c := range found.Columns {
		if c.Name == "id" {
			if c.DataType != connectors.TypeInteger {
				t.Errorf("id type = %q, want integer", c.DataType)
			}
			if c.IsPrimaryKey {
				sawPK = true
			}
		}
	}
	if !sawPK {
		t.Error("id not reported as primary key")
	}

	// A read query works.
	res, err := conn.RunQuery(ctx, `SELECT id, label FROM _ro_probe ORDER BY id`, nil, connectors.Limits{MaxRows: 10})
	if err != nil {
		t.Fatalf("RunQuery select: %v", err)
	}
	if len(res.Rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(res.Rows))
	}

	// A write is rejected: the connection is provably read-only.
	if _, err := conn.RunQuery(ctx, `INSERT INTO _ro_probe VALUES (3,'c')`, nil, connectors.DefaultLimits); err == nil {
		t.Fatal("INSERT through the read-only connector succeeded; read-only not enforced")
	}
}

func TestPostgresConnectorRowLimitTruncates(t *testing.T) {
	cfg, dsn := configFromEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("admin connect: %v", err)
	}
	defer admin.Close(ctx)

	res, err := connQuery(ctx, t, cfg, `SELECT g FROM generate_series(1,100) g`, connectors.Limits{MaxRows: 10})
	if err != nil {
		t.Fatalf("RunQuery: %v", err)
	}
	if len(res.Rows) != 10 {
		t.Fatalf("got %d rows, want 10 (capped)", len(res.Rows))
	}
	if !res.Truncated {
		t.Error("Truncated flag not set when row limit capped the result")
	}
}

func connQuery(ctx context.Context, t *testing.T, cfg connectors.PostgresConfig, sql string, lim connectors.Limits) (connectors.QueryResult, error) {
	t.Helper()
	conn, err := connectors.NewPostgres(ctx, cfg, connectors.DefaultLimits)
	if err != nil {
		t.Fatalf("NewPostgres: %v", err)
	}
	defer conn.Close()
	return conn.RunQuery(ctx, sql, nil, lim)
}
