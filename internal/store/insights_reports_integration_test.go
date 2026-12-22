package store_test

import (
	"testing"

	"github.com/business-lens/business-lens/internal/store"
	"github.com/business-lens/business-lens/internal/testdb"
)

// seedPublishedMetric creates a published metric over the seeded orders dataset,
// so Phase 9/10 tests have a governed metric to target, insight, and report on.
func seedPublishedMetric(t *testing.T, st *store.Store, org, user, key string) store.Metric {
	t.Helper()
	datasetID := seedDataset(t, st, org, user)
	m, err := st.CreateMetric(ctx(), store.CreateMetricInput{
		OrgID: org, ActorUserID: user,
		MetricKey: key, DisplayName: "Total " + key, DatasetID: datasetID,
		Definition: rawDef(t, map[string]any{"aggregation": "sum", "column": "amount"}),
		Status:     "published",
	})
	if err != nil {
		t.Fatalf("CreateMetric: %v", err)
	}
	return m
}

func TestMetricTargetsCRUD(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID
	m := seedPublishedMetric(t, st, org, user, "revenue")

	tgt, err := st.UpsertTarget(ctx(), store.UpsertTargetInput{
		OrgID: org, ActorUserID: user, MetricID: m.ID, TargetValue: 1000, Comparison: "gte",
	})
	if err != nil || tgt.TargetValue != 1000 || tgt.Comparison != "gte" {
		t.Fatalf("UpsertTarget = %+v err=%v", tgt, err)
	}

	// Upsert again replaces, not duplicates.
	tgt2, err := st.UpsertTarget(ctx(), store.UpsertTargetInput{
		OrgID: org, ActorUserID: user, MetricID: m.ID, TargetValue: 2000, Comparison: "lte",
	})
	if err != nil || tgt2.TargetValue != 2000 || tgt2.Comparison != "lte" {
		t.Fatalf("UpsertTarget(replace) = %+v err=%v", tgt2, err)
	}
	list, err := st.ListTargets(ctx(), org, user)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListTargets n=%d err=%v", len(list), err)
	}

	if err := st.DeleteTarget(ctx(), org, user, m.ID, ""); err != nil {
		t.Fatalf("DeleteTarget: %v", err)
	}
	list, _ = st.ListTargets(ctx(), org, user)
	if len(list) != 0 {
		t.Fatalf("ListTargets after delete n=%d", len(list))
	}
}

func TestInsightsRecordIdempotentAndTriage(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID
	m := seedPublishedMetric(t, st, org, user, "revenue")

	in := store.RecordInsightInput{
		OrgID: org, ActorUserID: user, MetricID: m.ID, MetricKey: m.MetricKey,
		Kind: "spike", Severity: "warning", Headline: "Revenue spiked",
		Detail: "stat signal", IsHypothesis: true, Payload: []byte(`{"score":3.1}`),
		PeriodKey: "2026-12",
	}
	created, err := st.RecordInsight(ctx(), in)
	if err != nil || !created {
		t.Fatalf("RecordInsight created=%v err=%v", created, err)
	}
	// Same (metric, kind, period) is idempotent.
	created2, err := st.RecordInsight(ctx(), in)
	if err != nil || created2 {
		t.Fatalf("RecordInsight(dup) created=%v err=%v, want false", created2, err)
	}

	open, err := st.OpenInsightCount(ctx(), org, user)
	if err != nil || open != 1 {
		t.Fatalf("OpenInsightCount = %d err=%v", open, err)
	}

	all, _ := st.ListInsights(ctx(), org, user, "open", 50)
	if len(all) != 1 || !all[0].IsHypothesis {
		t.Fatalf("ListInsights open = %+v", all)
	}

	if err := st.SetInsightStatus(ctx(), org, user, all[0].ID, "confirmed", ""); err != nil {
		t.Fatalf("SetInsightStatus: %v", err)
	}
	if open, _ := st.OpenInsightCount(ctx(), org, user); open != 0 {
		t.Fatalf("OpenInsightCount after confirm = %d, want 0", open)
	}
	confirmed, _ := st.ListInsights(ctx(), org, user, "confirmed", 50)
	if len(confirmed) != 1 || confirmed[0].ReviewedByName == "" {
		t.Fatalf("confirmed = %+v", confirmed)
	}
}

func TestAnomalyAlertsAndOrgsWithMetrics(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID
	m := seedPublishedMetric(t, st, org, user, "revenue")

	// A threshold alert and an anomaly alert on the same metric.
	if _, err := st.CreateAlert(ctx(), store.CreateAlertInput{
		OrgID: org, ActorUserID: user, MetricID: m.ID, Name: "thr",
		Comparison: "lt", Threshold: 5, Cadence: "daily",
	}); err != nil {
		t.Fatalf("CreateAlert(threshold): %v", err)
	}
	anom, err := st.CreateAlert(ctx(), store.CreateAlertInput{
		OrgID: org, ActorUserID: user, MetricID: m.ID, Name: "anom",
		Kind: "anomaly", MinSeverity: "warning",
	})
	if err != nil || anom.Kind != "anomaly" || anom.MinSeverity != "warning" {
		t.Fatalf("CreateAlert(anomaly) = %+v err=%v", anom, err)
	}

	// Only the anomaly alert is returned for the metric's anomaly watch.
	anoms, err := st.AnomalyAlertsForMetric(ctx(), org, user, m.ID)
	if err != nil || len(anoms) != 1 || anoms[0].ID != anom.ID {
		t.Fatalf("AnomalyAlertsForMetric = %+v err=%v", anoms, err)
	}

	// DueAlerts (threshold scheduler) must exclude anomaly alerts.
	due, err := st.DueAlerts(ctx(), 50)
	if err != nil {
		t.Fatalf("DueAlerts: %v", err)
	}
	for _, d := range due {
		if d.Name == "anom" {
			t.Fatalf("DueAlerts included an anomaly alert")
		}
	}

	orgs, err := st.OrgsWithPublishedMetrics(ctx())
	if err != nil {
		t.Fatalf("OrgsWithPublishedMetrics: %v", err)
	}
	found := false
	for _, o := range orgs {
		if o.OrgID == org && o.ActorUserID != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("OrgsWithPublishedMetrics did not include the seeded org")
	}
}

func TestReportsCRUDAndRuns(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID

	rep, err := st.CreateReport(ctx(), store.CreateReportInput{
		OrgID: org, ActorUserID: user, Name: "Exec Weekly",
		ReportType: "executive", Cadence: "weekly",
		Sections: []byte(`[{"type":"summary","title":"Summary"},{"type":"insights","title":"Insights"}]`),
	})
	if err != nil || rep.Cadence != "weekly" || rep.ReportType != "executive" {
		t.Fatalf("CreateReport = %+v err=%v", rep, err)
	}

	list, err := st.ListReports(ctx(), org, user)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListReports n=%d err=%v", len(list), err)
	}

	upd, err := st.UpdateReport(ctx(), store.UpdateReportInput{
		OrgID: org, ActorUserID: user, ReportID: rep.ID,
		Enabled: boolPtr(false),
	})
	if err != nil || upd.Enabled {
		t.Fatalf("UpdateReport = %+v err=%v", upd, err)
	}

	// Record a run, idempotent per (report, period).
	run, created, err := st.RecordReportRun(ctx(), store.RecordReportRunInput{
		OrgID: org, ActorUserID: user, ReportID: rep.ID,
		PeriodKey: "2026-W51", Title: "Exec Weekly — wk51",
		Content: []byte(`{"sections":[]}`),
	})
	if err != nil || !created || run.PeriodKey != "2026-W51" {
		t.Fatalf("RecordReportRun = %+v created=%v err=%v", run, created, err)
	}
	_, created2, err := st.RecordReportRun(ctx(), store.RecordReportRunInput{
		OrgID: org, ActorUserID: user, ReportID: rep.ID,
		PeriodKey: "2026-W51", Title: "dup", Content: []byte(`{}`),
	})
	if err != nil || created2 {
		t.Fatalf("RecordReportRun(dup) created=%v err=%v, want false", created2, err)
	}

	runs, err := st.ListReportRuns(ctx(), org, user, rep.ID, 50)
	if err != nil || len(runs) != 1 {
		t.Fatalf("ListReportRuns n=%d err=%v", len(runs), err)
	}
	full, err := st.ReportRunByID(ctx(), org, user, runs[0].ID)
	if err != nil || len(full.Content) == 0 {
		t.Fatalf("ReportRunByID = %+v err=%v", full, err)
	}
}

func boolPtr(b bool) *bool { return &b }
