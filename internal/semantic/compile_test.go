package semantic

import (
	"errors"
	"strings"
	"testing"
)

func testSource() Source {
	return Source{
		Ref: `"public"."orders"`,
		Columns: map[string]string{
			"id":           "integer",
			"amount":       "number",
			"status":       "text",
			"region":       "text",
			"customer_id":  "integer",
			"completed_at": "timestamp",
		},
	}
}

func TestCompileSumWithFilterAndGrain(t *testing.T) {
	def := Definition{
		Aggregation: AggSum,
		Column:      "amount",
		Filters:     []Filter{{Column: "status", Op: "=", Value: "completed"}},
		TimeColumn:  "completed_at",
	}
	c, err := Compile(def, testSource(), Request{TimeGrain: "month", OrderDesc: false, Limit: 100})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if !strings.Contains(c.SQL, `SUM("amount")`) {
		t.Errorf("missing SUM: %s", c.SQL)
	}
	if !strings.Contains(c.SQL, `date_trunc('month', "completed_at")`) {
		t.Errorf("missing grain: %s", c.SQL)
	}
	if !strings.Contains(c.SQL, `WHERE "status" = $1`) {
		t.Errorf("filter not parameterized: %s", c.SQL)
	}
	if !strings.Contains(c.SQL, "LIMIT 100") {
		t.Errorf("missing limit: %s", c.SQL)
	}
	if len(c.Args) != 1 || c.Args[0] != "completed" {
		t.Errorf("args = %v", c.Args)
	}
	if got := strings.Join(c.Columns, ","); got != "period,value" {
		t.Errorf("columns = %q", got)
	}
}

func TestCompileRatioWithMeasureFilters(t *testing.T) {
	def := Definition{
		Aggregation: AggRatio,
		Numerator: &Measure{
			Aggregation: AggCount,
			Filters:     []Filter{{Column: "status", Op: "=", Value: "returned"}},
		},
		Denominator: &Measure{Aggregation: AggCount},
	}
	c, err := Compile(def, testSource(), Request{})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if !strings.Contains(c.SQL, "FILTER (WHERE \"status\" = $1)") {
		t.Errorf("missing measure filter: %s", c.SQL)
	}
	if !strings.Contains(c.SQL, "NULLIF((COUNT(*)), 0)") {
		t.Errorf("missing divide-by-zero guard: %s", c.SQL)
	}
	if len(c.Args) != 1 || c.Args[0] != "returned" {
		t.Errorf("args = %v", c.Args)
	}
}

func TestCompileGroupByRanking(t *testing.T) {
	def := Definition{Aggregation: AggSum, Column: "amount"}
	c, err := Compile(def, testSource(), Request{GroupBy: []string{"region"}, OrderDesc: true, Limit: 10})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if !strings.Contains(c.SQL, `GROUP BY "region"`) {
		t.Errorf("missing group by: %s", c.SQL)
	}
	if !strings.Contains(c.SQL, "ORDER BY value DESC") {
		t.Errorf("missing ranking order: %s", c.SQL)
	}
}

func TestCompileRejectsUnknownColumn(t *testing.T) {
	def := Definition{Aggregation: AggSum, Column: "amount"}
	_, err := Compile(def, testSource(), Request{GroupBy: []string{"nope"}})
	if !errors.Is(err, ErrUnknownColumn) {
		t.Fatalf("got %v, want ErrUnknownColumn", err)
	}
}

func TestCompileRejectsInvalidDefinition(t *testing.T) {
	// ratio without denominator
	def := Definition{Aggregation: AggRatio, Numerator: &Measure{Aggregation: AggCount}}
	if _, err := Compile(def, testSource(), Request{}); !errors.Is(err, ErrInvalidDefinition) {
		t.Fatalf("got %v, want ErrInvalidDefinition", err)
	}
	// sum without a column
	if _, err := Compile(Definition{Aggregation: AggSum}, testSource(), Request{}); !errors.Is(err, ErrInvalidDefinition) {
		t.Fatalf("sum w/o column: got %v, want ErrInvalidDefinition", err)
	}
}

func TestCompileInFilter(t *testing.T) {
	def := Definition{
		Aggregation: AggCount,
		Filters:     []Filter{{Column: "region", Op: "in", Value: []any{"US", "EU"}}},
	}
	c, err := Compile(def, testSource(), Request{})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if !strings.Contains(c.SQL, `"region" IN ($1, $2)`) {
		t.Errorf("missing IN clause: %s", c.SQL)
	}
	if len(c.Args) != 2 {
		t.Errorf("args = %v", c.Args)
	}
}
