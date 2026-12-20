package migrate

import (
	"strings"
	"testing"
)

func TestExtractUp(t *testing.T) {
	content := `-- +goose Up
CREATE TABLE a (id int);
-- +goose StatementBegin
CREATE FUNCTION f() RETURNS int LANGUAGE sql AS $$ SELECT 1 $$;
-- +goose StatementEnd
CREATE TABLE b (id int);

-- +goose Down
DROP TABLE b;
DROP TABLE a;`

	up := ExtractUp(content)

	for _, want := range []string{"CREATE TABLE a", "CREATE FUNCTION f()", "CREATE TABLE b"} {
		if !strings.Contains(up, want) {
			t.Errorf("Up section missing %q; got:\n%s", want, up)
		}
	}
	if strings.Contains(up, "DROP TABLE") {
		t.Errorf("Up section should not include Down statements; got:\n%s", up)
	}
	if strings.Contains(up, "+goose") {
		t.Errorf("Up section should not include goose annotations; got:\n%s", up)
	}
}

func TestExtractUpEmpty(t *testing.T) {
	if got := ExtractUp("-- no annotations here\nSELECT 1;"); got != "" {
		t.Errorf("without an Up marker, ExtractUp should be empty; got %q", got)
	}
}
