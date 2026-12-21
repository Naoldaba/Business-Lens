package sqlgate

import (
	"errors"
	"strings"
	"testing"
)

func allow(tables ...string) Options {
	return Options{MaxRows: 500, AllowedTables: tables, RequireAllowedTables: true}
}

func TestAcceptsBoundedSelect(t *testing.T) {
	c, err := Check(`SELECT region, SUM(amount) FROM orders GROUP BY region`, allow("orders"))
	if err != nil {
		t.Fatalf("unexpected rejection: %v", err)
	}
	if !strings.Contains(c.SQL, "LIMIT 500") {
		t.Errorf("LIMIT not injected: %s", c.SQL)
	}
	if len(c.Tables) != 1 || c.Tables[0] != "orders" {
		t.Errorf("tables = %v", c.Tables)
	}
}

func TestKeepsExistingLimit(t *testing.T) {
	c, err := Check(`SELECT * FROM orders LIMIT 10`, allow("orders"))
	if err != nil {
		t.Fatalf("rejected: %v", err)
	}
	if strings.Count(strings.ToUpper(c.SQL), "LIMIT") != 1 {
		t.Errorf("limit duplicated: %s", c.SQL)
	}
}

func TestAcceptsCTEAndJoin(t *testing.T) {
	sql := `WITH recent AS (SELECT * FROM orders)
	        SELECT c.name, COUNT(*) FROM recent r JOIN customers c ON c.id = r.customer_id GROUP BY c.name`
	if _, err := Check(sql, allow("orders", "customers")); err != nil {
		t.Fatalf("rejected valid CTE/join: %v", err)
	}
}

func TestRejectsWrites(t *testing.T) {
	cases := []string{
		`DELETE FROM orders`,
		`UPDATE orders SET amount = 0`,
		`INSERT INTO orders VALUES (1)`,
		`DROP TABLE orders`,
		`TRUNCATE orders`,
		`SELECT * FROM orders; DROP TABLE orders`,
		`CREATE TABLE x (id int)`,
		`SELECT * INTO new_tbl FROM orders`,
	}
	for _, sql := range cases {
		var rej *Rejection
		if _, err := Check(sql, allow("orders")); !errors.As(err, &rej) {
			t.Errorf("expected rejection for %q, got %v", sql, err)
		}
	}
}

func TestRejectsUnsafeFunctions(t *testing.T) {
	for _, sql := range []string{
		`SELECT pg_sleep(10)`,
		`SELECT pg_read_file('/etc/passwd')`,
		`SELECT current_setting('app.current_org')`,
	} {
		var rej *Rejection
		if _, err := Check(sql, Options{MaxRows: 100}); !errors.As(err, &rej) {
			t.Errorf("expected rejection for %q, got %v", sql, err)
		}
	}
}

func TestRejectsUnknownTableWhenRequired(t *testing.T) {
	var rej *Rejection
	if _, err := Check(`SELECT * FROM users`, allow("orders")); !errors.As(err, &rej) {
		t.Fatalf("expected rejection for disallowed table, got %v", err)
	}
	// Without the requirement, an unknown table is allowed (postgres path relies
	// on least-privilege read-only credentials instead).
	if _, err := Check(`SELECT * FROM anything`, Options{MaxRows: 100}); err != nil {
		t.Fatalf("unexpected rejection without allow-list: %v", err)
	}
}

func TestCommentsStrippedCannotHideWrites(t *testing.T) {
	sql := `SELECT * FROM orders /* ; DROP TABLE orders */ WHERE id = 1`
	if _, err := Check(sql, allow("orders")); err != nil {
		t.Fatalf("comment with inert text should pass: %v", err)
	}
	// A real statement after a line comment is still two statements.
	sql2 := "SELECT 1 FROM orders -- comment\n; DROP TABLE orders"
	var rej *Rejection
	if _, err := Check(sql2, allow("orders")); !errors.As(err, &rej) {
		t.Errorf("expected rejection, got %v", err)
	}
}
