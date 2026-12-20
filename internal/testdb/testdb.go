// Package testdb provides a PostgreSQL fixture for integration tests. It is
// test-support code: tests call Setup, which skips when TEST_DATABASE_URL is
// unset so the default `go test ./...` run needs no database, and provisions a
// pristine schema (all migrations applied) when it is set — as CI does with a
// Postgres service.
package testdb

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/business-lens/business-lens/internal/migrate"
	"github.com/business-lens/business-lens/internal/store"
)

// appRole / appPassword is the non-superuser role the store connects as during
// tests, so Row-Level Security is actually enforced (a superuser would bypass
// it). Production should likewise use a least-privilege, non-BYPASSRLS role.
const (
	appRole     = "bl_app"
	appPassword = "bl_app_pw"
)

// Setup returns a Store backed by a freshly-migrated database connected as a
// non-superuser role, plus a cleanup function. It calls t.Skip when
// TEST_DATABASE_URL is not set.
func Setup(t *testing.T) (*store.Store, func()) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping database integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	conn, err := migrate.SimpleConn(ctx, dsn)
	if err != nil {
		t.Fatalf("connect (admin): %v", err)
	}
	// Pristine schema every run.
	if _, err := conn.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("reset schema: %v", err)
	}
	if err := migrate.ApplyAll(ctx, conn, migrationsDir(t)); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	// Create the least-privilege login role the store connects as, and grant it
	// DML on the freshly-migrated schema, so Row-Level Security is enforced.
	grants := `
		DROP ROLE IF EXISTS ` + appRole + `;
		CREATE ROLE ` + appRole + ` LOGIN PASSWORD '` + appPassword + `' NOSUPERUSER NOBYPASSRLS;
		GRANT USAGE ON SCHEMA public TO ` + appRole + `;
		GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO ` + appRole + `;
		GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO ` + appRole + `;`
	if _, err := conn.Exec(ctx, grants); err != nil {
		t.Fatalf("provision app role: %v", err)
	}
	conn.Close(ctx)

	st, err := store.New(context.Background(), appDSN(t, dsn))
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	return st, st.Close
}

// migrationsDir locates infra/migrations relative to this source file.
func migrationsDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate testdb source file")
	}
	// internal/testdb/testdb.go -> repo root is three levels up.
	root := filepath.Join(filepath.Dir(thisFile), "..", "..")
	return filepath.Join(root, "infra", "migrations")
}

// appDSN rewrites the admin DSN to connect as the least-privilege app role.
func appDSN(t *testing.T, dsn string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	u.User = url.UserPassword(appRole, appPassword)
	return u.String()
}
