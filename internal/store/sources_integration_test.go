package store_test

import (
	"errors"
	"testing"

	"github.com/business-lens/business-lens/internal/store"
	"github.com/business-lens/business-lens/internal/testdb"
)

func i64(v int64) *int64 { return &v }

func TestImportFileAndSample(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID

	dataset := store.DiscoveredDataset{
		TableName: "customers", DisplayName: "customers", Kind: "file", RowCount: i64(2),
		Columns: []store.DiscoveredColumn{
			{Name: "id", Ordinal: 1, DataType: "integer"},
			{Name: "name", Ordinal: 2, DataType: "text"},
		},
	}
	rows := [][]any{
		{int64(1), "Acme"},
		{int64(2), "Globex"},
	}
	src, ds, err := st.ImportFile(ctx(), store.ImportFileInput{
		OrgID: org, ActorUserID: user, SourceName: "customers.csv",
		Dataset: dataset, Rows: rows,
	})
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}
	if src.Kind != "file" || src.Status != "connected" {
		t.Errorf("source = %+v", src)
	}

	detail, err := st.DataSourceByID(ctx(), org, user, src.ID)
	if err != nil {
		t.Fatalf("DataSourceByID: %v", err)
	}
	if len(detail.Datasets) != 1 || len(detail.Datasets[0].Columns) != 2 {
		t.Fatalf("detail datasets/columns wrong: %+v", detail.Datasets)
	}

	cols, sample, err := st.DatasetSample(ctx(), org, user, ds.ID, 50)
	if err != nil {
		t.Fatalf("DatasetSample: %v", err)
	}
	if len(cols) != 2 || len(sample) != 2 {
		t.Fatalf("sample cols=%v rows=%d", cols, len(sample))
	}
	// JSON numbers decode as float64.
	if sample[0]["name"] != "Acme" {
		t.Errorf("row0 name = %v", sample[0]["name"])
	}
}

func TestDataSourceTenantIsolation(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	a, _ := signup(t, st, "Acme", "a@acme.test")
	b, _ := signup(t, st, "Beta", "b@beta.test")

	_, _, err := st.ImportFile(ctx(), store.ImportFileInput{
		OrgID: a.Organization.ID, ActorUserID: a.User.ID, SourceName: "a.csv",
		Dataset: store.DiscoveredDataset{TableName: "t", Kind: "file", RowCount: i64(0),
			Columns: []store.DiscoveredColumn{{Name: "x", Ordinal: 1, DataType: "text"}}},
	})
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}

	// Org A sees its source; org B sees none.
	aList, err := st.ListDataSources(ctx(), a.Organization.ID, a.User.ID)
	if err != nil || len(aList) != 1 {
		t.Fatalf("A list: n=%d err=%v", len(aList), err)
	}
	bList, err := st.ListDataSources(ctx(), b.Organization.ID, b.User.ID)
	if err != nil {
		t.Fatalf("B list err: %v", err)
	}
	if len(bList) != 0 {
		t.Fatalf("tenant isolation breach: org B sees %d of org A's sources", len(bList))
	}

	// Org B cannot read org A's source by id.
	if _, err := st.DataSourceByID(ctx(), b.Organization.ID, b.User.ID, aList[0].ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("cross-tenant read: got %v, want ErrNotFound", err)
	}
}

func TestSaveDiscoveredSchemaResolvesRelationships(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	org, user := res.Organization.ID, res.User.ID

	src, err := st.CreateDataSource(ctx(), store.CreateDataSourceInput{
		OrgID: org, ActorUserID: user, Name: "warehouse", Kind: "postgres",
		Host: "db", Port: 5432, Database: "shop", DBUsername: "ro", SSLMode: "disable",
		Credentials: []byte{0x01, 0x02},
	})
	if err != nil {
		t.Fatalf("CreateDataSource: %v", err)
	}

	disc := store.Discovery{
		Datasets: []store.DiscoveredDataset{
			{SchemaName: "public", TableName: "orders", Kind: "table", RowCount: i64(10),
				Columns: []store.DiscoveredColumn{
					{Name: "id", Ordinal: 1, DataType: "integer", IsPrimaryKey: true},
					{Name: "customer_id", Ordinal: 2, DataType: "integer"},
				}},
			{SchemaName: "public", TableName: "customers", Kind: "table", RowCount: i64(3),
				Columns: []store.DiscoveredColumn{
					{Name: "id", Ordinal: 1, DataType: "integer", IsPrimaryKey: true},
				}},
		},
		Relationships: []store.DiscoveredRelationship{
			{ConstraintName: "orders_customer_fk",
				FromSchema: "public", FromTable: "orders", FromColumn: "customer_id",
				ToSchema: "public", ToTable: "customers", ToColumn: "id"},
		},
	}
	if err := st.SaveDiscoveredSchema(ctx(), org, user, src.ID, disc, ""); err != nil {
		t.Fatalf("SaveDiscoveredSchema: %v", err)
	}

	detail, err := st.DataSourceByID(ctx(), org, user, src.ID)
	if err != nil {
		t.Fatalf("DataSourceByID: %v", err)
	}
	if detail.Source.Status != "connected" {
		t.Errorf("status = %q, want connected", detail.Source.Status)
	}
	if len(detail.Datasets) != 2 {
		t.Fatalf("got %d datasets, want 2", len(detail.Datasets))
	}
	if len(detail.Relationships) != 1 {
		t.Fatalf("got %d relationships, want 1", len(detail.Relationships))
	}
	rel := detail.Relationships[0]
	if rel.FromColumn != "customer_id" || rel.ToColumn != "id" {
		t.Errorf("relationship columns wrong: %+v", rel)
	}

	// Re-saving replaces the previous discovery (no duplicate datasets).
	if err := st.SaveDiscoveredSchema(ctx(), org, user, src.ID, disc, ""); err != nil {
		t.Fatalf("re-save: %v", err)
	}
	detail2, _ := st.DataSourceByID(ctx(), org, user, src.ID)
	if len(detail2.Datasets) != 2 {
		t.Fatalf("after re-sync got %d datasets, want 2", len(detail2.Datasets))
	}
}
