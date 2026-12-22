package server_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"testing"

	aiv1 "github.com/business-lens/business-lens/proto/gen/go/businesslens/v1"
)

// Phase 11/12 HTTP wiring: forecast preview/CRUD over a time-aware metric (with a
// faked AI projection), and the agent runtime end to end — a monitoring run that
// proposes a consequential action, which is then gated through the approval inbox.
// The forecaster/agent math is covered by the Python and store unit tests; this
// asserts the routes, RBAC, resolveMetric pipeline, and approval gate are wired.

// importTimeseries uploads a CSV with a date column and returns its source id.
func importTimeseries(t *testing.T, c *http.Client, tsURL string) string {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "sales.csv")
	if err != nil {
		t.Fatalf("form file: %v", err)
	}
	csv := "day,amount\n" +
		"2026-01-05,100\n2026-02-05,120\n2026-03-05,140\n2026-04-05,160\n" +
		"2026-05-05,180\n2026-06-05,200\n2026-07-05,220\n2026-08-05,240\n"
	_, _ = io.WriteString(fw, csv)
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
	_ = json.Unmarshal(raw, &body)
	if body.Source.ID == "" {
		t.Fatalf("no source id: %s", raw)
	}
	return body.Source.ID
}

func firstDatasetID(t *testing.T, c *http.Client, tsURL, sourceID string) string {
	t.Helper()
	status, body := req(t, c, http.MethodGet, tsURL+"/v1/sources/"+sourceID, nil)
	if status != 200 {
		t.Fatalf("GET source = %d", status)
	}
	datasets, _ := body["datasets"].([]any)
	if len(datasets) == 0 {
		t.Fatalf("no datasets for source")
	}
	ds, _ := datasets[0].(map[string]any)
	id, _ := ds["id"].(string)
	if id == "" {
		t.Fatalf("no dataset id in %v", ds)
	}
	return id
}

// createTimeMetric publishes a sum(amount) metric with a time column and returns its id.
func createTimeMetric(t *testing.T, c *http.Client, tsURL, datasetID string) string {
	t.Helper()
	status, body := req(t, c, http.MethodPost, tsURL+"/v1/metrics", map[string]any{
		"metric_key":   "revenue",
		"display_name": "Revenue",
		"dataset_id":   datasetID,
		"status":       "published",
		"definition": map[string]any{
			"aggregation": "sum", "column": "amount", "time_column": "day", "format": "currency",
		},
	})
	if status != http.StatusCreated {
		t.Fatalf("create metric = %d %v", status, body)
	}
	m, _ := body["metric"].(map[string]any)
	id, _ := m["id"].(string)
	if id == "" {
		t.Fatalf("no metric id in %v", body)
	}
	return id
}

func cannedForecast(_ *aiv1.ForecastRequest) *aiv1.ForecastResponse {
	return &aiv1.ForecastResponse{
		MetricKey: "revenue", Ok: true, Method: "holt_damped", BacktestMape: 6.5, BacktestPoints: 3,
		MethodVersion: "forecast-v1",
		Assumptions:   []string{"This is a projection, not a fact."},
		Points: []*aiv1.ForecastPoint{
			{Period: "2026-09-01", Expected: 260, Lower: 240, Upper: 280, Best: 280, Worst: 240},
			{Period: "2026-10-01", Expected: 280, Lower: 250, Upper: 310, Best: 310, Worst: 250},
		},
		Scenarios: []*aiv1.ForecastScenario{
			{Name: "expected", Total: 540, Final: 280, Note: "central"},
			{Name: "best", Total: 590, Final: 310, Note: "optimistic"},
			{Name: "worst", Total: 490, Final: 240, Note: "pessimistic"},
		},
	}
}

func TestForecastFlow(t *testing.T) {
	ts := newTestServerAI(t, fakeAI{
		fn:   func(_ *aiv1.GenerateQueryRequest) *aiv1.GenerateQueryResponse { return &aiv1.GenerateQueryResponse{} },
		fcFn: cannedForecast,
	}).URL
	admin := signupAdmin(t, ts)
	sourceID := importTimeseries(t, admin, ts)
	datasetID := firstDatasetID(t, admin, ts, sourceID)
	metricID := createTimeMetric(t, admin, ts, datasetID)

	// Empty to start.
	if status, body := req(t, admin, http.MethodGet, ts+"/v1/forecasts", nil); status != 200 {
		t.Fatalf("GET /v1/forecasts = %d", status)
	} else if fc, _ := body["forecasts"].([]any); len(fc) != 0 {
		t.Fatalf("forecasts = %d, want 0", len(fc))
	}

	// Ad-hoc what-if preview.
	status, body := req(t, admin, http.MethodPost, ts+"/v1/forecasts/preview", map[string]any{
		"metric_id": metricID, "grain": "month", "horizon": 6, "confidence": 0.8,
	})
	if status != 200 || body["status"] != "ok" {
		t.Fatalf("preview = %d %v", status, body)
	}
	fcBody, _ := body["forecast"].(map[string]any)
	if ok, _ := fcBody["ok"].(bool); !ok {
		t.Fatalf("preview forecast not ok: %v", fcBody)
	}
	if pts, _ := fcBody["points"].([]any); len(pts) != 2 {
		t.Fatalf("preview points = %d, want 2", len(pts))
	}

	// A non-time-aware metric is rejected (never invent a series).
	if st2, _ := req(t, admin, http.MethodPost, ts+"/v1/metrics", map[string]any{
		"metric_key": "cnt", "display_name": "Count", "dataset_id": datasetID, "status": "published",
		"definition": map[string]any{"aggregation": "count"},
	}); st2 != http.StatusCreated {
		t.Fatalf("create count metric = %d", st2)
	}
	// Fetch the count metric id.
	_, mlist := req(t, admin, http.MethodGet, ts+"/v1/metrics", nil)
	var countID string
	for _, mi := range mlist["metrics"].([]any) {
		m := mi.(map[string]any)
		if m["metric_key"] == "cnt" {
			countID, _ = m["id"].(string)
		}
	}
	if st3, _ := req(t, admin, http.MethodPost, ts+"/v1/forecasts/preview",
		map[string]any{"metric_id": countID}); st3 != http.StatusBadRequest {
		t.Fatalf("preview non-time metric = %d, want 400", st3)
	}

	// Save + run a forecast, then read it back with its latest run.
	status, body = req(t, admin, http.MethodPost, ts+"/v1/forecasts", map[string]any{
		"metric_id": metricID, "name": "Revenue 6mo", "grain": "month", "horizon": 6, "cadence": "manual",
	})
	if status != http.StatusCreated {
		t.Fatalf("create forecast = %d %v", status, body)
	}
	fID, _ := body["forecast"].(map[string]any)["id"].(string)

	if st, b := req(t, admin, http.MethodPost, ts+"/v1/forecasts/"+fID+"/run", nil); st != 200 || b["status"] != "generated" {
		t.Fatalf("run forecast = %d %v", st, b)
	}
	status, body = req(t, admin, http.MethodGet, ts+"/v1/forecasts/"+fID, nil)
	if status != 200 || body["latest_run"] == nil {
		t.Fatalf("get forecast = %d %v", status, body)
	}
}

func TestAgentMonitoringAndApprovalGate(t *testing.T) {
	ts := newTestServerAI(t, fakeAI{
		fn: func(_ *aiv1.GenerateQueryRequest) *aiv1.GenerateQueryResponse { return &aiv1.GenerateQueryResponse{} },
	}).URL
	admin := signupAdmin(t, ts)
	sourceID := importTimeseries(t, admin, ts)
	datasetID := firstDatasetID(t, admin, ts, sourceID)
	metricID := createTimeMetric(t, admin, ts, datasetID)

	// Set an unreachable target so monitoring finds the metric "off target".
	if st, _ := req(t, admin, http.MethodPut, ts+"/v1/metrics/"+metricID+"/target",
		map[string]any{"target_value": 1e12, "comparison": "gte"}); st != 200 {
		t.Fatalf("set target = %d", st)
	}

	// Create a monitoring agent permitted to propose actions.
	status, body := req(t, admin, http.MethodPost, ts+"/v1/agents", map[string]any{
		"name": "KPI Monitor", "agent_type": "monitoring", "goal": "watch revenue",
		"cadence": "manual", "can_propose_actions": true,
		"config": map[string]any{"metric_ids": []string{metricID}, "recipients": []string{"ops@acme.test"}},
	})
	if status != http.StatusCreated {
		t.Fatalf("create agent = %d %v", status, body)
	}
	agentID, _ := body["agent"].(map[string]any)["id"].(string)

	// Run it: it should complete and propose a notification (metric is off target).
	status, body = req(t, admin, http.MethodPost, ts+"/v1/agents/"+agentID+"/run", nil)
	if status != 200 || body["status"] != "completed" {
		t.Fatalf("run agent = %d %v", status, body)
	}
	run, _ := body["run"].(map[string]any)
	runID, _ := run["id"].(string)
	if pc, _ := run["proposals_count"].(float64); pc < 1 {
		t.Fatalf("proposals_count = %v, want >= 1 (%v)", run["proposals_count"], run)
	}

	// The run's activity log has steps, including a finding and a proposal.
	status, body = req(t, admin, http.MethodGet, ts+"/v1/agents/runs/"+runID, nil)
	if status != 200 {
		t.Fatalf("get run = %d %v", status, body)
	}
	steps, _ := body["steps"].([]any)
	if len(steps) < 2 {
		t.Fatalf("steps = %d, want >= 2", len(steps))
	}

	// The proposed action is pending in the approval inbox — never executed by the agent.
	status, body = req(t, admin, http.MethodGet, ts+"/v1/agents/approvals?status=pending", nil)
	if status != 200 {
		t.Fatalf("list approvals = %d", status)
	}
	approvals, _ := body["approvals"].([]any)
	if len(approvals) < 1 {
		t.Fatalf("pending approvals = %d, want >= 1", len(approvals))
	}
	apID, _ := approvals[0].(map[string]any)["id"].(string)

	// A human approves it → executed.
	status, body = req(t, admin, http.MethodPost, ts+"/v1/agents/approvals/"+apID+"/decision",
		map[string]any{"decision": "approve"})
	if status != 200 {
		t.Fatalf("decide approval = %d %v", status, body)
	}
	if ap, _ := body["approval"].(map[string]any); ap["status"] != "executed" {
		t.Fatalf("approval status = %v, want executed", body["approval"])
	}

	// Inbox is now clear.
	if _, b := req(t, admin, http.MethodGet, ts+"/v1/agents/approvals?status=pending", nil); func() bool {
		ap, _ := b["approvals"].([]any)
		return len(ap) != 0
	}() {
		t.Fatalf("pending approvals not cleared after approve")
	}
}
