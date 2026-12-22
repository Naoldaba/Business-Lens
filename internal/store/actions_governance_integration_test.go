package store_test

import (
	"testing"

	"github.com/business-lens/business-lens/internal/store"
	"github.com/business-lens/business-lens/internal/testdb"
)

// Phase 13/14 store coverage: the controlled-action lifecycle (destinations,
// approval-gated requests, tasks, workflows + idempotent firing) and governance
// (policy upsert, auto column classification, masking lookup).

func TestActionLifecycle(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID

	dest, err := st.CreateDestination(ctx(), store.CreateDestinationInput{
		OrgID: org, ActorUserID: user, Name: "Ops inbox", Kind: "email",
		Config: []byte(`{"address":"ops@acme.test"}`),
	})
	if err != nil || dest.Kind != "email" {
		t.Fatalf("CreateDestination = %+v err=%v", dest, err)
	}

	// A create_task action: pending → approved → executed (reversible).
	a, err := st.CreateAction(ctx(), store.CreateActionInput{
		OrgID: org, ActorUserID: user, ActionType: "create_task", Title: "Follow up on churn",
		Payload: []byte(`{"task_title":"Follow up on churn"}`), RequiresApproval: true, Status: "pending",
	})
	if err != nil || a.Status != "pending" {
		t.Fatalf("CreateAction = %+v err=%v", a, err)
	}

	if n, _ := st.PendingActionCount(ctx(), org, user); n != 1 {
		t.Fatalf("PendingActionCount = %d, want 1", n)
	}

	approved, err := st.DecideAction(ctx(), org, user, a.ID, "approved", "looks good", "")
	if err != nil || approved.Status != "approved" || approved.DecidedByName == "" {
		t.Fatalf("DecideAction = %+v err=%v", approved, err)
	}

	task, err := st.CreateTask(ctx(), store.CreateTaskInput{
		OrgID: org, ActorUserID: user, Title: "Follow up on churn", SourceType: "action",
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	exec, err := st.RecordActionResult(ctx(), org, user, a.ID, "executed",
		[]byte(`{"ok":true}`), task.ID, "")
	if err != nil || exec.Status != "executed" || exec.RollbackRef != task.ID {
		t.Fatalf("RecordActionResult = %+v err=%v", exec, err)
	}

	// Rollback: cancel the task, mark the action rolled_back.
	cancelled, err := st.SetTaskStatus(ctx(), org, user, task.ID, "cancelled", "")
	if err != nil || cancelled.Status != "cancelled" {
		t.Fatalf("SetTaskStatus = %+v err=%v", cancelled, err)
	}
	rb, err := st.RecordActionResult(ctx(), org, user, a.ID, "rolled_back", []byte(`{}`), task.ID, "")
	if err != nil || rb.Status != "rolled_back" {
		t.Fatalf("RecordActionResult(rollback) = %+v err=%v", rb, err)
	}

	if n, _ := st.PendingActionCount(ctx(), org, user); n != 0 {
		t.Fatalf("PendingActionCount after decision = %d, want 0", n)
	}
	acts, err := st.ListActions(ctx(), org, user, "", 50)
	if err != nil || len(acts) != 1 {
		t.Fatalf("ListActions n=%d err=%v", len(acts), err)
	}
}

func TestWorkflowIdempotentFiring(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID
	m := seedPublishedMetric(t, st, org, user, "revenue")

	wf, err := st.CreateWorkflow(ctx(), store.CreateWorkflowInput{
		OrgID: org, ActorUserID: user, Name: "Revenue alert", TriggerType: "metric_threshold",
		MetricID: m.ID, Comparison: "lt", Threshold: 1000, ActionType: "create_task", Cadence: "daily",
	})
	if err != nil || wf.MetricKey != "revenue" {
		t.Fatalf("CreateWorkflow = %+v err=%v", wf, err)
	}

	// A workflow fires at most one pending request per (workflow, period_key).
	mk := func() error {
		_, err := st.CreateAction(ctx(), store.CreateActionInput{
			OrgID: org, ActorUserID: user, ActionType: "create_task", Title: "Revenue alert",
			Payload: []byte(`{"period_key":"2026-12-22"}`), WorkflowID: wf.ID, Status: "pending",
		})
		return err
	}
	if err := mk(); err != nil {
		t.Fatalf("first workflow action: %v", err)
	}
	if err := mk(); err != store.ErrConflict {
		t.Fatalf("duplicate workflow action err=%v, want ErrConflict", err)
	}

	list, err := st.ListWorkflows(ctx(), org, user)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListWorkflows n=%d err=%v", len(list), err)
	}
	if err := st.DeleteWorkflow(ctx(), org, user, wf.ID, ""); err != nil {
		t.Fatalf("DeleteWorkflow: %v", err)
	}
}

func TestGovernanceAndClassification(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID

	// Defaults when nothing is saved.
	g, err := st.GetGovernance(ctx(), org, user)
	if err != nil || !g.MaskingEnabled || len(g.ApprovedSourceKinds) != 2 {
		t.Fatalf("GetGovernance defaults = %+v err=%v", g, err)
	}
	g2, err := st.UpsertGovernance(ctx(), store.UpsertGovernanceInput{
		OrgID: org, ActorUserID: user, RetentionDays: 90, MaskingEnabled: true, ExportEnabled: false,
		ApprovedSourceKinds: []string{"postgres", "file", "mysql"}, ApprovedModels: []string{"claude-opus-5-5"},
	})
	if err != nil || g2.RetentionDays != 90 || g2.ExportEnabled || len(g2.ApprovedSourceKinds) != 3 {
		t.Fatalf("UpsertGovernance = %+v err=%v", g2, err)
	}

	// A dataset with an email column is auto-classified PII at import.
	_, ds, err := st.ImportFile(ctx(), store.ImportFileInput{
		OrgID: org, ActorUserID: user, SourceName: "customers.csv",
		Dataset: store.DiscoveredDataset{
			TableName: "customers", DisplayName: "customers", Kind: "file", RowCount: i64(1),
			Columns: []store.DiscoveredColumn{
				{Name: "id", Ordinal: 1, DataType: "integer"},
				{Name: "email", Ordinal: 2, DataType: "text"},
			},
		},
		Rows: [][]any{{int64(1), "jane@acme.test"}},
	})
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}

	sensitive, err := st.ListSensitiveColumns(ctx(), org, user)
	if err != nil || len(sensitive) != 1 || sensitive[0].Column != "email" || sensitive[0].Sensitivity != "pii" {
		t.Fatalf("ListSensitiveColumns = %+v err=%v", sensitive, err)
	}

	maskBy, err := st.MaskingByDataset(ctx(), org, user, ds.ID)
	if err != nil || maskBy["email"] == "" {
		t.Fatalf("MaskingByDataset = %+v err=%v", maskBy, err)
	}

	// Manual override is recorded.
	if err := st.SetColumnSensitivity(ctx(), org, user, ds.ID, "email", "restricted", "redact", ""); err != nil {
		t.Fatalf("SetColumnSensitivity: %v", err)
	}
	again, _ := st.ListSensitiveColumns(ctx(), org, user)
	if len(again) != 1 || again[0].Sensitivity != "restricted" || again[0].SensitivitySource != "manual" {
		t.Fatalf("after override = %+v", again)
	}
}
