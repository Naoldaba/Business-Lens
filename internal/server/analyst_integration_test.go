package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"testing"

	aiv1 "github.com/business-lens/business-lens/proto/gen/go/businesslens/v1"
)

// fakeAI is an injectable AI generator for analyst tests: it returns whatever
// its function produces for the request, so a test controls the "LLM" output.
type fakeAI struct {
	fn   func(*aiv1.GenerateQueryRequest) *aiv1.GenerateQueryResponse
	fcFn func(*aiv1.ForecastRequest) *aiv1.ForecastResponse
}

func (f fakeAI) GenerateQuery(_ context.Context, req *aiv1.GenerateQueryRequest) (*aiv1.GenerateQueryResponse, error) {
	return f.fn(req), nil
}

// DetectInsights is a no-op for analyst tests (Phase 9 detection is exercised
// separately); it satisfies the aiclient.Generator interface.
func (f fakeAI) DetectInsights(_ context.Context, _ *aiv1.DetectInsightsRequest) (*aiv1.DetectInsightsResponse, error) {
	return &aiv1.DetectInsightsResponse{}, nil
}

// Forecast returns a controllable forecast for Phase 11 tests, or an empty
// (ok=false) response when no function is set; it satisfies aiclient.Generator.
func (f fakeAI) Forecast(_ context.Context, req *aiv1.ForecastRequest) (*aiv1.ForecastResponse, error) {
	if f.fcFn != nil {
		return f.fcFn(req), nil
	}
	return &aiv1.ForecastResponse{}, nil
}

// signupAdmin creates an org+admin over HTTP and returns the authed client.
func signupAdmin(t *testing.T, ts string) *http.Client {
	t.Helper()
	c := newClient(t)
	status, _ := req(t, c, http.MethodPost, ts+"/v1/auth/signup", map[string]string{
		"email": "admin@acme.test", "password": "password1234", "name": "Admin", "organization_name": "Acme",
	})
	if status != http.StatusCreated {
		t.Fatalf("signup = %d", status)
	}
	return c
}

// importOrders uploads a small orders.csv and returns the created source id.
func importOrders(t *testing.T, c *http.Client, tsURL string) string {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "orders.csv")
	if err != nil {
		t.Fatalf("form file: %v", err)
	}
	_, _ = io.WriteString(fw, "id,amount,status\n1,10,completed\n2,20,returned\n3,30,completed\n")
	_ = mw.Close()

	httpReq, _ := http.NewRequest(http.MethodPost, tsURL+"/v1/sources/files", &buf)
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.Do(httpReq)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("import status = %d: %s", resp.StatusCode, raw)
	}
	var body struct {
		Source struct {
			ID string `json:"id"`
		} `json:"source"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode import: %v", err)
	}
	if body.Source.ID == "" {
		t.Fatalf("no source id in import response: %s", raw)
	}
	return body.Source.ID
}

func TestAnalystAnswersOverFileSource(t *testing.T) {
	ai := fakeAI{fn: func(r *aiv1.GenerateQueryRequest) *aiv1.GenerateQueryResponse {
		// Build a grouped aggregate over the first dataset's reference (alias).
		ref := r.GetDatasets()[0].GetName()
		return &aiv1.GenerateQueryResponse{
			Sql: "SELECT status, SUM(amount) AS value FROM " + ref +
				" GROUP BY status ORDER BY value DESC",
			Title:       "Total amount by status",
			Explanation: "Summed amount grouped by status.",
			ChartType:   "bar",
			Provider:    "fake",
		}
	}}
	ts := newTestServerAI(t, ai).URL
	c := signupAdmin(t, ts)
	sourceID := importOrders(t, c, ts)

	status, body := req(t, c, http.MethodPost, ts+"/v1/analyst/query", map[string]string{
		"source_id": sourceID, "question": "total amount by status",
	})
	if status != http.StatusOK {
		t.Fatalf("analyst query = %d (%v)", status, body)
	}
	if body["status"] != "answer" {
		t.Fatalf("status = %v, want answer (%v)", body["status"], body)
	}
	rows, _ := body["rows"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (%v)", len(rows), body)
	}
	// completed total (40) should outrank returned (20).
	first := rows[0].(map[string]any)
	if first["status"] != "completed" {
		t.Errorf("row0 status = %v, want completed", first["status"])
	}
}

func TestAnalystClarificationIsNotExecuted(t *testing.T) {
	ai := fakeAI{fn: func(_ *aiv1.GenerateQueryRequest) *aiv1.GenerateQueryResponse {
		return &aiv1.GenerateQueryResponse{
			NeedsClarification: true,
			Clarification:      "Which status do you mean?",
			Provider:           "fake",
		}
	}}
	ts := newTestServerAI(t, ai).URL
	c := signupAdmin(t, ts)
	sourceID := importOrders(t, c, ts)

	status, body := req(t, c, http.MethodPost, ts+"/v1/analyst/query", map[string]string{
		"source_id": sourceID, "question": "show me returns",
	})
	if status != http.StatusOK {
		t.Fatalf("analyst query = %d", status)
	}
	if body["status"] != "clarification" {
		t.Fatalf("status = %v, want clarification", body["status"])
	}
	if body["rows"] != nil {
		t.Errorf("clarification should not carry rows")
	}
}

func TestAnalystBlocksUnsafeSQL(t *testing.T) {
	ai := fakeAI{fn: func(_ *aiv1.GenerateQueryRequest) *aiv1.GenerateQueryResponse {
		return &aiv1.GenerateQueryResponse{
			Sql:      "DELETE FROM orders",
			Provider: "fake",
		}
	}}
	ts := newTestServerAI(t, ai).URL
	c := signupAdmin(t, ts)
	sourceID := importOrders(t, c, ts)

	status, body := req(t, c, http.MethodPost, ts+"/v1/analyst/query", map[string]string{
		"source_id": sourceID, "question": "delete everything",
	})
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("blocked status = %d, want 422 (%v)", status, body)
	}
	if body["status"] != "blocked" {
		t.Fatalf("status = %v, want blocked", body["status"])
	}
}
