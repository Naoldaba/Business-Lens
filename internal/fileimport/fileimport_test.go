package fileimport

import (
	"testing"

	"github.com/business-lens/business-lens/internal/connectors"
)

func TestParseCSVInfersTypes(t *testing.T) {
	csv := "id,name,amount,active,signed_up\n" +
		"1,Acme,19.99,true,2026-01-02\n" +
		"2,Globex,5,false,2026-03-15\n"
	ds, err := Parse("customers.csv", []byte(csv))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ds.Name != "customers" {
		t.Errorf("name = %q, want customers", ds.Name)
	}
	want := map[string]string{
		"id":        connectors.TypeInteger,
		"name":      connectors.TypeText,
		"amount":    connectors.TypeNumber,
		"active":    connectors.TypeBoolean,
		"signed_up": connectors.TypeDate,
	}
	if len(ds.Columns) != len(want) {
		t.Fatalf("got %d columns, want %d", len(ds.Columns), len(want))
	}
	for _, c := range ds.Columns {
		if want[c.Name] != c.DataType {
			t.Errorf("column %q: type = %q, want %q", c.Name, c.DataType, want[c.Name])
		}
	}
	if len(ds.Rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(ds.Rows))
	}
	// Typed conversion: id -> int64, amount -> float64, active -> bool.
	if v, ok := ds.Rows[0][0].(int64); !ok || v != 1 {
		t.Errorf("row0 id = %v (%T), want int64 1", ds.Rows[0][0], ds.Rows[0][0])
	}
	if v, ok := ds.Rows[0][2].(float64); !ok || v != 19.99 {
		t.Errorf("row0 amount = %v (%T), want float64 19.99", ds.Rows[0][2], ds.Rows[0][2])
	}
	if v, ok := ds.Rows[0][3].(bool); !ok || v != true {
		t.Errorf("row0 active = %v (%T), want bool true", ds.Rows[0][3], ds.Rows[0][3])
	}
}

func TestParseCSVEmptyCellsBecomeNull(t *testing.T) {
	csv := "a,b\n1,\n,2\n"
	ds, err := Parse("t.csv", []byte(csv))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ds.Rows[0][1] != nil {
		t.Errorf("empty cell = %v, want nil", ds.Rows[0][1])
	}
	if ds.Rows[1][0] != nil {
		t.Errorf("empty cell = %v, want nil", ds.Rows[1][0])
	}
}

func TestDedupeHeaders(t *testing.T) {
	got := dedupeHeaders([]string{"id", "id", "", "Name"})
	if got[0] != "id" || got[1] != "id_2" || got[2] != "column_3" || got[3] != "Name" {
		t.Errorf("dedupeHeaders = %v", got)
	}
}

func TestParseRejectsUnknownType(t *testing.T) {
	if _, err := Parse("data.bin", []byte("x")); err == nil {
		t.Fatal("expected error for unsupported extension")
	}
}

func TestParseEmptyFile(t *testing.T) {
	if _, err := Parse("empty.csv", []byte("")); err != ErrEmpty {
		t.Fatalf("got %v, want ErrEmpty", err)
	}
}

func TestInferTypeMixedFallsBackToText(t *testing.T) {
	if got := inferType([]string{"1", "two", "3"}); got != connectors.TypeText {
		t.Errorf("mixed column type = %q, want text", got)
	}
	if got := inferType([]string{"", ""}); got != connectors.TypeText {
		t.Errorf("all-empty column type = %q, want text", got)
	}
}
