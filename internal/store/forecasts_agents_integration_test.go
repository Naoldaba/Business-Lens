package store_test

import (
	"testing"
	"time"

	"github.com/business-lens/business-lens/internal/store"
	"github.com/business-lens/business-lens/internal/testdb"
)

// Phase 11/12 store coverage: forecast definitions + idempotent run snapshots, and
// the agent lifecycle (runs, logged steps, and the human-approval gate).

func TestForecastsCRUDAndRuns(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID
	m := seedPublishedMetric(t, st, org, user, "revenue")

	f, err := st.CreateForecast(ctx(), store.CreateForecastInput{
		OrgID: org, ActorUserID: user, MetricID: m.ID, Name: "Revenue 6mo",
		Grain: "month", Horizon: 6, Confidence: 0.8, Cadence: "weekly",
	})
	if err != nil || f.Horizon != 6 || f.Confidence != 0.8 || f.MetricKey != "revenue" {
		t.Fatalf("CreateForecast = %+v err=%v", f, err)
	}

	list, err := st.ListForecasts(ctx(), org, user)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListForecasts n=%d err=%v", len(list), err)
	}

	h := 9
	upd, err := st.UpdateForecast(ctx(), store.UpdateForecastInput{
		OrgID: org, ActorUserID: user, ForecastID: f.ID, Horizon: &h, Enabled: boolPtr(false),
	})
	if err != nil || upd.Horizon != 9 || upd.Enabled {
		t.Fatalf("UpdateForecast = %+v err=%v", upd, err)
	}

	// Record a run, idempotent per (forecast, period).
	run, created, err := st.RecordForecastRun(ctx(), store.RecordForecastRunInput{
		OrgID: org, ActorUserID: user, ForecastID: f.ID, MetricID: m.ID,
		Grain: "month", Horizon: 6, Method: "holt_damped", BacktestMAPE: 7.5,
		Content:   []byte(`{"points":[{"period":"2027-01-01","expected":100}]}`),
		PeriodKey: "2026-W51",
	})
	if err != nil || !created || run.Method != "holt_damped" {
		t.Fatalf("RecordForecastRun = %+v created=%v err=%v", run, created, err)
	}
	_, created2, err := st.RecordForecastRun(ctx(), store.RecordForecastRunInput{
		OrgID: org, ActorUserID: user, ForecastID: f.ID, Grain: "month", Horizon: 6,
		Content: []byte(`{}`), PeriodKey: "2026-W51",
	})
	if err != nil || created2 {
		t.Fatalf("RecordForecastRun(dup) created=%v err=%v, want false", created2, err)
	}

	runs, err := st.ListForecastRuns(ctx(), org, user, f.ID, 50)
	if err != nil || len(runs) != 1 {
		t.Fatalf("ListForecastRuns n=%d err=%v", len(runs), err)
	}
	latest, err := st.LatestForecastRun(ctx(), org, user, f.ID)
	if err != nil || len(latest.Content) == 0 || latest.BacktestMAPE != 7.5 {
		t.Fatalf("LatestForecastRun = %+v err=%v", latest, err)
	}

	if err := st.DeleteForecast(ctx(), org, user, f.ID, ""); err != nil {
		t.Fatalf("DeleteForecast: %v", err)
	}
	list, _ = st.ListForecasts(ctx(), org, user)
	if len(list) != 0 {
		t.Fatalf("ListForecasts after delete n=%d", len(list))
	}
}

func TestAgentLifecycleAndApprovals(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID

	agent, err := st.CreateAgent(ctx(), store.CreateAgentInput{
		OrgID: org, ActorUserID: user, Name: "KPI Monitor", AgentType: "monitoring",
		Goal: "Watch KPIs", Config: []byte(`{"recipients":["ops@acme.test"]}`),
		Cadence: "daily", MaxSteps: 20, CanProposeActions: true,
	})
	if err != nil || agent.AgentType != "monitoring" || !agent.CanProposeActions {
		t.Fatalf("CreateAgent = %+v err=%v", agent, err)
	}

	if list, err := st.ListAgents(ctx(), org, user); err != nil || len(list) != 1 {
		t.Fatalf("ListAgents n=%d err=%v", len(list), err)
	}

	// Run lifecycle: start, log steps, finish.
	runID, err := st.StartAgentRun(ctx(), org, user, agent.ID, "manual")
	if err != nil || runID == "" {
		t.Fatalf("StartAgentRun = %q err=%v", runID, err)
	}
	for i, title := range []string{"Plan", "Checked revenue", "Finding"} {
		if err := st.AppendAgentStep(ctx(), org, user, runID, i, "note", title, "detail", nil); err != nil {
			t.Fatalf("AppendAgentStep[%d]: %v", i, err)
		}
	}
	if err := st.FinishAgentRun(ctx(), store.FinishAgentRunInput{
		OrgID: org, ActorUserID: user, AgentID: agent.ID, RunID: runID,
		Status: "completed", Summary: "done", StepsCount: 3, ProposalsCount: 1,
	}, nil); err != nil {
		t.Fatalf("FinishAgentRun: %v", err)
	}

	run, steps, err := st.AgentRunByID(ctx(), org, user, runID)
	if err != nil || run.Status != "completed" || run.StepsCount != 3 || len(steps) != 3 {
		t.Fatalf("AgentRunByID run=%+v steps=%d err=%v", run, len(steps), err)
	}
	if steps[0].Seq != 0 || steps[2].Title != "Finding" {
		t.Fatalf("steps out of order: %+v", steps)
	}

	// Approval gate: propose, list pending, decide.
	apID, err := st.CreateApproval(ctx(), store.CreateApprovalInput{
		OrgID: org, ActorUserID: user, AgentID: agent.ID, RunID: runID,
		ActionType: "notify", Title: "Notify ops", Detail: "2 metrics off target",
		Payload: []byte(`{"recipients":["ops@acme.test"]}`),
	})
	if err != nil || apID == "" {
		t.Fatalf("CreateApproval = %q err=%v", apID, err)
	}
	if n, _ := st.PendingApprovalCount(ctx(), org, user); n != 1 {
		t.Fatalf("PendingApprovalCount = %d, want 1", n)
	}

	ap, err := st.DecideApproval(ctx(), org, user, apID, "approve", "looks good", "")
	if err != nil || ap.Status != "executed" || ap.DecidedByName == "" {
		t.Fatalf("DecideApproval = %+v err=%v", ap, err)
	}
	if n, _ := st.PendingApprovalCount(ctx(), org, user); n != 0 {
		t.Fatalf("PendingApprovalCount after decide = %d, want 0", n)
	}
	// Deciding an already-decided approval is a no-op (not found as pending).
	if _, err := st.DecideApproval(ctx(), org, user, apID, "reject", "", ""); err == nil {
		t.Fatalf("DecideApproval(already decided) err=nil, want ErrNotFound")
	}

	// Scheduler view: a daily agent with a due next_run is discoverable across tenants.
	// Use a time safely in the past so the check is immune to host/DB clock skew.
	nowDue := time.Now().UTC().Add(-time.Hour)
	if _, err := st.UpdateAgent(ctx(), store.UpdateAgentInput{
		OrgID: org, ActorUserID: user, AgentID: agent.ID, NextRunAt: &nowDue,
	}); err != nil {
		t.Fatalf("UpdateAgent(next_run): %v", err)
	}
	due, err := st.DueAgents(ctx(), 50)
	if err != nil {
		t.Fatalf("DueAgents: %v", err)
	}
	found := false
	for _, d := range due {
		if d.ID == agent.ID && d.OrgID == org && d.ActorUserID != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("DueAgents did not include the due agent")
	}
}
