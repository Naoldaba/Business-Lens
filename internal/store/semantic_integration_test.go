package store_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/business-lens/business-lens/internal/store"
	"github.com/business-lens/business-lens/internal/testdb"
)

// seedDataset imports a small file dataset and returns its id, so metric tests
// have a real base dataset with known columns.
func seedDataset(t *testing.T, st *store.Store, org, user string) string {
	t.Helper()
	_, ds, err := st.ImportFile(ctx(), store.ImportFileInput{
		OrgID: org, ActorUserID: user, SourceName: "orders.csv",
		Dataset: store.DiscoveredDataset{
			TableName: "orders", DisplayName: "orders", Kind: "file", RowCount: i64(3),
			Columns: []store.DiscoveredColumn{
				{Name: "id", Ordinal: 1, DataType: "integer"},
				{Name: "amount", Ordinal: 2, DataType: "number"},
				{Name: "status", Ordinal: 3, DataType: "text"},
			},
		},
		Rows: [][]any{
			{int64(1), 10.0, "completed"},
			{int64(2), 20.0, "returned"},
			{int64(3), 30.0, "completed"},
		},
	})
	if err != nil {
		t.Fatalf("seed dataset: %v", err)
	}
	return ds.ID
}

func rawDef(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal def: %v", err)
	}
	return b
}

func TestMetricCreateVersionAndRevert(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID
	datasetID := seedDataset(t, st, org, user)

	m, err := st.CreateMetric(ctx(), store.CreateMetricInput{
		OrgID: org, ActorUserID: user,
		MetricKey: "total_sales", DisplayName: "Total Sales", DatasetID: datasetID,
		Definition: rawDef(t, map[string]any{"aggregation": "sum", "column": "amount"}),
		Status:     "published",
		Synonyms:   []string{"sales", "revenue"},
	})
	if err != nil {
		t.Fatalf("CreateMetric: %v", err)
	}
	if m.CurrentVersion != 1 || len(m.Synonyms) != 2 {
		t.Fatalf("metric = %+v", m)
	}

	// Edit the definition -> a new version, pointer advances.
	up, err := st.UpdateMetric(ctx(), store.UpdateMetricInput{
		OrgID: org, ActorUserID: user, MetricID: m.ID,
		Definition: rawDef(t, map[string]any{"aggregation": "avg", "column": "amount"}),
		ChangeNote: "switch to average",
	})
	if err != nil {
		t.Fatalf("UpdateMetric: %v", err)
	}
	if up.CurrentVersion != 2 {
		t.Fatalf("version = %d, want 2", up.CurrentVersion)
	}

	versions, err := st.MetricVersions(ctx(), org, user, m.ID)
	if err != nil || len(versions) != 2 {
		t.Fatalf("versions: n=%d err=%v", len(versions), err)
	}

	// Revert to v1 -> appends v3 with v1's definition.
	rev, err := st.RevertMetric(ctx(), org, user, m.ID, 1, "")
	if err != nil {
		t.Fatalf("RevertMetric: %v", err)
	}
	if rev.CurrentVersion != 3 {
		t.Fatalf("after revert version = %d, want 3", rev.CurrentVersion)
	}
	var def map[string]any
	if err := json.Unmarshal(rev.Definition, &def); err != nil {
		t.Fatalf("unmarshal reverted def: %v", err)
	}
	if def["aggregation"] != "sum" {
		t.Errorf("reverted aggregation = %v, want sum", def["aggregation"])
	}
}

func TestMetricResolutionAndSynonym(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID
	datasetID := seedDataset(t, st, org, user)

	m, err := st.CreateMetric(ctx(), store.CreateMetricInput{
		OrgID: org, ActorUserID: user,
		MetricKey: "net_return_rate", DisplayName: "Net Return Rate", DatasetID: datasetID,
		Definition: rawDef(t, map[string]any{
			"aggregation": "ratio",
			"numerator": map[string]any{
				"aggregation": "count",
				"filters":     []any{map[string]any{"column": "status", "op": "=", "value": "returned"}},
			},
			"denominator": map[string]any{"aggregation": "count"},
		}),
		Status:   "published",
		Synonyms: []string{"return rate"},
	})
	if err != nil {
		t.Fatalf("CreateMetric: %v", err)
	}

	// Resolution brings back the dataset column types for compilation.
	resn, err := st.MetricResolutionByID(ctx(), org, user, m.ID)
	if err != nil {
		t.Fatalf("MetricResolutionByID: %v", err)
	}
	if resn.DatasetKind != "file" || resn.TableName != "orders" {
		t.Errorf("resolution dataset = %+v", resn)
	}
	if resn.Columns["status"] != "text" {
		t.Errorf("columns = %v", resn.Columns)
	}

	// Synonym routes a phrase to the governed metric.
	cands, err := st.ResolveTerm(ctx(), org, user, "Return Rate")
	if err != nil {
		t.Fatalf("ResolveTerm: %v", err)
	}
	found := false
	for _, c := range cands {
		if c.TargetType == "metric" && c.MetricKey == "net_return_rate" {
			found = true
		}
	}
	if !found {
		t.Fatalf("synonym did not resolve: %+v", cands)
	}
}

func TestMetricTenantIsolation(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	a, _ := signup(t, st, "Acme", "a@acme.test")
	b, _ := signup(t, st, "Beta", "b@beta.test")
	datasetID := seedDataset(t, st, a.Organization.ID, a.User.ID)

	m, err := st.CreateMetric(ctx(), store.CreateMetricInput{
		OrgID: a.Organization.ID, ActorUserID: a.User.ID,
		MetricKey: "k", DisplayName: "K", DatasetID: datasetID,
		Definition: rawDef(t, map[string]any{"aggregation": "count"}),
	})
	if err != nil {
		t.Fatalf("CreateMetric: %v", err)
	}

	bList, err := st.ListMetrics(ctx(), b.Organization.ID, b.User.ID)
	if err != nil {
		t.Fatalf("B list: %v", err)
	}
	if len(bList) != 0 {
		t.Fatalf("tenant leak: org B sees %d metrics", len(bList))
	}
	if _, err := st.MetricByID(ctx(), b.Organization.ID, b.User.ID, m.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("cross-tenant metric read: got %v, want ErrNotFound", err)
	}
}
