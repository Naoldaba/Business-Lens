package server_test

import (
	"net/http"
	"testing"
)

// TestDimensionAndGlossaryCreation guards the created_by foreign key on the
// semantic-layer side tables: a dimension and a glossary term must persist with
// the acting user as author (not the organization id), so the insert does not
// violate the users(id) foreign key.
func TestDimensionAndGlossaryCreation(t *testing.T) {
	ts := newTestServer(t).URL
	c := signupAdmin(t, ts)

	status, body := req(t, c, http.MethodPost, ts+"/v1/dimensions", map[string]string{
		"dimension_key": "region",
		"display_name":  "Region",
		"description":   "Sales region",
	})
	if status != http.StatusCreated {
		t.Fatalf("create dimension = %d (%v)", status, body)
	}

	status, body = req(t, c, http.MethodPost, ts+"/v1/glossary", map[string]string{
		"term":       "MRR",
		"definition": "Monthly recurring revenue",
	})
	if status != http.StatusCreated {
		t.Fatalf("create glossary term = %d (%v)", status, body)
	}
}
