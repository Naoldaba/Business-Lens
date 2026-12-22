package server_test

import (
	"net/http"
	"testing"

	aiv1 "github.com/business-lens/business-lens/proto/gen/go/businesslens/v1"
)

// Phase 9/10 HTTP wiring: insights scan, report definition + generation, and the
// dashboard-generation guard. Detection/report math is covered by the store and
// Python unit tests; this asserts the routes, RBAC, and pipelines are wired.

func TestInsightsAndReportsFlow(t *testing.T) {
	ts := newTestServerAI(t, fakeAI{fn: func(_ *aiv1.GenerateQueryRequest) *aiv1.GenerateQueryResponse {
		return &aiv1.GenerateQueryResponse{}
	}}).URL
	admin := signupAdmin(t, ts)

	// --- Insights: empty list + scan over a fresh org (no time metrics) --------
	if status, body := req(t, admin, http.MethodGet, ts+"/v1/insights", nil); status != 200 {
		t.Fatalf("GET /v1/insights = %d", status)
	} else if open, _ := body["open"].(float64); open != 0 {
		t.Fatalf("open = %v, want 0", body["open"])
	}

	status, body := req(t, admin, http.MethodPost, ts+"/v1/insights/scan", nil)
	if status != 200 || body["status"] != "scanned" {
		t.Fatalf("POST /v1/insights/scan = %d %v", status, body)
	}

	// --- Reports: create, list, run, read the run ------------------------------
	status, body = req(t, admin, http.MethodPost, ts+"/v1/reports", map[string]any{
		"name":        "Exec Weekly",
		"report_type": "executive",
		"cadence":     "manual",
		"sections": []map[string]any{
			{"type": "heading", "title": "Overview"},
			{"type": "summary", "title": "AI weekly summary"},
			{"type": "insights", "title": "Open insights"},
		},
	})
	if status != http.StatusCreated {
		t.Fatalf("POST /v1/reports = %d %v", status, body)
	}
	report, _ := body["report"].(map[string]any)
	reportID, _ := report["id"].(string)
	if reportID == "" {
		t.Fatalf("no report id in %v", body)
	}

	if status, body := req(t, admin, http.MethodGet, ts+"/v1/reports", nil); status != 200 {
		t.Fatalf("GET /v1/reports = %d", status)
	} else if reports, _ := body["reports"].([]any); len(reports) != 1 {
		t.Fatalf("reports len = %d, want 1", len(reports))
	}

	status, body = req(t, admin, http.MethodPost, ts+"/v1/reports/"+reportID+"/run", nil)
	if status != 200 || body["status"] != "generated" {
		t.Fatalf("POST run = %d %v", status, body)
	}
	run, _ := body["run"].(map[string]any)
	runID, _ := run["id"].(string)
	if runID == "" {
		t.Fatalf("no run id in %v", body)
	}

	status, body = req(t, admin, http.MethodGet, ts+"/v1/reports/runs/"+runID, nil)
	if status != 200 {
		t.Fatalf("GET run = %d %v", status, body)
	}
	fullRun, _ := body["run"].(map[string]any)
	content, _ := fullRun["content"].(map[string]any)
	sections, _ := content["sections"].([]any)
	if len(sections) != 3 {
		t.Fatalf("run sections = %d, want 3", len(sections))
	}

	// --- Dashboard generation guard: no published metrics => 422 ---------------
	if status, _ := req(t, admin, http.MethodPost, ts+"/v1/dashboards/generate",
		map[string]any{"prompt": "revenue"}); status != http.StatusUnprocessableEntity {
		t.Fatalf("POST /v1/dashboards/generate (no metrics) = %d, want 422", status)
	}

	// --- Templates endpoints ---------------------------------------------------
	if status, body := req(t, admin, http.MethodGet, ts+"/v1/dashboards/templates", nil); status != 200 {
		t.Fatalf("GET /v1/dashboards/templates = %d", status)
	} else if tpls, _ := body["templates"].([]any); len(tpls) == 0 {
		t.Fatalf("no dashboard templates")
	}
	if status, body := req(t, admin, http.MethodGet, ts+"/v1/reports/templates", nil); status != 200 {
		t.Fatalf("GET /v1/reports/templates = %d", status)
	} else if tpls, _ := body["templates"].([]any); len(tpls) == 0 {
		t.Fatalf("no report templates")
	}
}
