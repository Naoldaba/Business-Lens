package store_test

import (
	"fmt"
	"testing"

	"github.com/business-lens/business-lens/internal/testdb"
)

// TestRunReadQueryOverFileDataset proves an imported file can be queried as a
// typed table: the dataset_rows JSONB is projected to real columns via a CTE and
// aggregated read-only, mirroring the analyst's file-execution path.
func TestRunReadQueryOverFileDataset(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID
	datasetID := seedDataset(t, st, org, user) // orders: id int, amount number, status text

	cte := fmt.Sprintf(
		`WITH orders AS (
		   SELECT NULLIF(data->>'id','')::bigint AS "id",
		          NULLIF(data->>'amount','')::numeric AS "amount",
		          data->>'status' AS "status"
		   FROM public.dataset_rows WHERE dataset_id = $1::uuid)
		 SELECT "status", SUM("amount") AS value
		 FROM orders GROUP BY "status" ORDER BY value DESC LIMIT 500`)

	cols, rows, truncated, elapsed, err := st.RunReadQuery(ctx(), org, user, cte, []any{datasetID}, 500)
	if err != nil {
		t.Fatalf("RunReadQuery: %v", err)
	}
	if truncated {
		t.Errorf("unexpected truncation")
	}
	if elapsed < 0 {
		t.Errorf("elapsed = %d", elapsed)
	}
	if len(cols) != 2 || cols[0] != "status" || cols[1] != "value" {
		t.Fatalf("columns = %v", cols)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (completed, returned)", len(rows))
	}
	// Highest total first: completed = 10 + 30 = 40.
	if fmt.Sprint(rows[0][0]) != "completed" {
		t.Errorf("row0 status = %v, want completed", rows[0][0])
	}
}

// TestRunReadQueryIsReadOnly proves the app database rejects a write even if one
// reached this path (defense in depth behind the sqlgate).
func TestRunReadQueryIsReadOnly(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID
	seedDataset(t, st, org, user)

	_, _, _, _, err := st.RunReadQuery(ctx(), org, user,
		`DELETE FROM dataset_rows`, nil, 500)
	if err == nil {
		t.Fatal("expected read-only transaction to reject DELETE")
	}
}
