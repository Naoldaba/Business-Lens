package server_test

import (
	"context"
	"net/http"
	"testing"

	aiv1 "github.com/business-lens/business-lens/proto/gen/go/businesslens/v1"
)

// recordingAI remembers every request it received, so a test can assert on the
// prior context carried into a follow-up.
type recordingAI struct {
	reqs []*aiv1.GenerateQueryRequest
	fn   func(*aiv1.GenerateQueryRequest) *aiv1.GenerateQueryResponse
}

func (f *recordingAI) GenerateQuery(_ context.Context, req *aiv1.GenerateQueryRequest) (*aiv1.GenerateQueryResponse, error) {
	f.reqs = append(f.reqs, req)
	return f.fn(req), nil
}

func (f *recordingAI) DetectInsights(_ context.Context, _ *aiv1.DetectInsightsRequest) (*aiv1.DetectInsightsResponse, error) {
	return &aiv1.DetectInsightsResponse{}, nil
}

func (f *recordingAI) Forecast(_ context.Context, _ *aiv1.ForecastRequest) (*aiv1.ForecastResponse, error) {
	return &aiv1.ForecastResponse{}, nil
}

// aggregateOverFirst builds a grouped aggregate over the first dataset's alias.
func aggregateOverFirst(r *aiv1.GenerateQueryRequest) *aiv1.GenerateQueryResponse {
	ref := r.GetDatasets()[0].GetName()
	return &aiv1.GenerateQueryResponse{
		Sql: "SELECT status, SUM(amount) AS value FROM " + ref +
			" GROUP BY status ORDER BY value DESC",
		Title:       "Total amount by status",
		Explanation: "Summed amount grouped by status.",
		ChartType:   "bar",
		Provider:    "fake",
	}
}

func TestAnalystAnswerCarriesEvidenceAndThreadsConversation(t *testing.T) {
	ai := &recordingAI{fn: aggregateOverFirst}
	ts := newTestServerAI(t, ai).URL
	c := signupAdmin(t, ts)
	sourceID := importOrders(t, c, ts)

	status, body := req(t, c, http.MethodPost, ts+"/v1/analyst/query", map[string]string{
		"source_id": sourceID, "question": "total amount by status",
	})
	if status != http.StatusOK || body["status"] != "answer" {
		t.Fatalf("query = %d status=%v (%v)", status, body["status"], body)
	}

	// Phase 5: the answer carries evidence tracing to the source table/fields.
	ev, ok := body["evidence"].(map[string]any)
	if !ok {
		t.Fatalf("answer missing evidence object: %v", body)
	}
	tables, _ := ev["source_tables"].([]any)
	if len(tables) == 0 {
		t.Fatalf("evidence has no source tables: %v", ev)
	}
	first := tables[0].(map[string]any)
	if first["table"] == nil || first["table"] == "" {
		t.Errorf("evidence source table has no name: %v", first)
	}
	if cols, _ := first["columns"].([]any); len(cols) == 0 {
		t.Errorf("evidence source table has no columns: %v", first)
	}

	// Phase 6: the answer is threaded into a new conversation.
	convID, _ := body["conversation_id"].(string)
	if convID == "" {
		t.Fatalf("answer did not return a conversation_id: %v", body)
	}

	// The conversation lists and reopens with the turn intact.
	status, list := req(t, c, http.MethodGet, ts+"/v1/conversations", nil)
	if status != http.StatusOK {
		t.Fatalf("list conversations = %d", status)
	}
	if convos, _ := list["conversations"].([]any); len(convos) != 1 {
		t.Fatalf("want 1 conversation, got %v", list["conversations"])
	}
	status, got := req(t, c, http.MethodGet, ts+"/v1/conversations/"+convID, nil)
	if status != http.StatusOK {
		t.Fatalf("get conversation = %d (%v)", status, got)
	}
	turns, _ := got["turns"].([]any)
	if len(turns) != 1 {
		t.Fatalf("want 1 turn, got %v", got["turns"])
	}
}

func TestAnalystFollowUpInheritsPriorContext(t *testing.T) {
	ai := &recordingAI{fn: aggregateOverFirst}
	ts := newTestServerAI(t, ai).URL
	c := signupAdmin(t, ts)
	sourceID := importOrders(t, c, ts)

	// First question starts a conversation.
	_, body := req(t, c, http.MethodPost, ts+"/v1/analyst/query", map[string]string{
		"source_id": sourceID, "question": "total amount by status",
	})
	convID, _ := body["conversation_id"].(string)
	if convID == "" {
		t.Fatalf("no conversation_id from first turn: %v", body)
	}

	// Follow-up in the same conversation must carry the prior question + SQL.
	status, _ := req(t, c, http.MethodPost, ts+"/v1/analyst/query", map[string]string{
		"source_id": sourceID, "question": "only completed ones", "conversation_id": convID,
	})
	if status != http.StatusOK {
		t.Fatalf("follow-up = %d", status)
	}
	if len(ai.reqs) != 2 {
		t.Fatalf("want 2 AI calls, got %d", len(ai.reqs))
	}
	last := ai.reqs[1]
	if last.GetPriorQuestion() != "total amount by status" {
		t.Errorf("prior_question = %q, want the first question", last.GetPriorQuestion())
	}
	if last.GetPriorSql() == "" {
		t.Errorf("follow-up did not inherit prior SQL")
	}
}

func TestSavedAnalysisRoundTrip(t *testing.T) {
	ai := &recordingAI{fn: aggregateOverFirst}
	ts := newTestServerAI(t, ai).URL
	c := signupAdmin(t, ts)
	sourceID := importOrders(t, c, ts)

	// Save an analysis snapshot (as the client would, from an answer it holds).
	status, saved := req(t, c, http.MethodPost, ts+"/v1/analyses", map[string]any{
		"name":      "Amount by status",
		"source_id": sourceID,
		"question":  "total amount by status",
		"result": map[string]any{
			"status": "answer", "sql": "SELECT 1", "columns": []string{"value"},
			"rows": []map[string]any{{"value": 40}},
		},
	})
	if status != http.StatusCreated {
		t.Fatalf("save analysis = %d (%v)", status, saved)
	}
	a, _ := saved["analysis"].(map[string]any)
	id, _ := a["id"].(string)
	if id == "" {
		t.Fatalf("saved analysis missing id: %v", saved)
	}

	// It reopens with its result snapshot intact.
	status, got := req(t, c, http.MethodGet, ts+"/v1/analyses/"+id, nil)
	if status != http.StatusOK {
		t.Fatalf("get analysis = %d", status)
	}
	ga, _ := got["analysis"].(map[string]any)
	result, _ := ga["result"].(map[string]any)
	if result["sql"] != "SELECT 1" {
		t.Errorf("reopened analysis lost its SQL: %v", result)
	}

	// And it can be deleted.
	if status, _ := req(t, c, http.MethodDelete, ts+"/v1/analyses/"+id, nil); status != http.StatusOK {
		t.Fatalf("delete analysis = %d", status)
	}
	if status, _ := req(t, c, http.MethodGet, ts+"/v1/analyses/"+id, nil); status != http.StatusNotFound {
		t.Fatalf("get deleted analysis = %d, want 404", status)
	}
}

func TestAnalystSuggestionsGrounded(t *testing.T) {
	ai := &recordingAI{fn: aggregateOverFirst}
	ts := newTestServerAI(t, ai).URL
	c := signupAdmin(t, ts)
	sourceID := importOrders(t, c, ts)

	status, body := req(t, c, http.MethodGet, ts+"/v1/analyst/suggestions?source_id="+sourceID, nil)
	if status != http.StatusOK {
		t.Fatalf("suggestions = %d", status)
	}
	suggestions, _ := body["suggestions"].([]any)
	if len(suggestions) == 0 {
		t.Fatalf("expected grounded suggestions, got none")
	}
}
