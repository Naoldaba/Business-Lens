package connectors

// Phase 14: the connector catalog (docs/implementation_plan.md Phase 14; spec
// §3.A full). Business Lens targets a broad set of sources — relational
// databases, cloud warehouses, spreadsheets, and SaaS tools. The catalog declares
// each supported type with the metadata guided setup and the admin "approved
// sources" control need; the Postgres and file connectors are implemented today,
// the rest are declared with a status so the product roadmap and the governance
// allow-list can reference them without pretending they execute.
//
// Declaring a type here never bypasses governance: a source can only be added if
// its kind is in the org's approved_source_kinds policy.

// Category groups connector types for the catalog UI.
type Category string

const (
	CategoryDatabase  Category = "database"
	CategoryWarehouse Category = "warehouse"
	CategoryFile      Category = "file"
	CategorySheets    Category = "sheets"
	CategorySaaS      Category = "saas"
)

// Availability describes how ready a connector type is.
type Availability string

const (
	// Available: implemented and executable today.
	Available Availability = "available"
	// Planned: declared on the roadmap; not yet executable.
	Planned Availability = "planned"
)

// ConnectorType is a catalog entry.
type ConnectorType struct {
	Kind         string       `json:"kind"`
	Label        string       `json:"label"`
	Category     Category     `json:"category"`
	Availability Availability `json:"availability"`
	ReadOnly     bool         `json:"read_only"`
	Scheduled    bool         `json:"scheduled_sync"`
	Incremental  bool         `json:"incremental"`
	Description  string       `json:"description"`
}

// Catalog is the ordered list of supported connector types.
var Catalog = []ConnectorType{
	{Kind: "postgres", Label: "PostgreSQL", Category: CategoryDatabase, Availability: Available,
		ReadOnly: true, Scheduled: true, Incremental: true,
		Description: "Read-only connection to a PostgreSQL database with schema discovery and scheduled sync."},
	{Kind: "file", Label: "CSV / Excel", Category: CategoryFile, Availability: Available,
		ReadOnly: true, Scheduled: false, Incremental: false,
		Description: "Import a CSV or Excel file as a queryable, tenant-scoped dataset."},
	{Kind: "mysql", Label: "MySQL", Category: CategoryDatabase, Availability: Planned,
		ReadOnly: true, Scheduled: true, Incremental: true,
		Description: "Read-only MySQL / MariaDB connection."},
	{Kind: "sqlserver", Label: "SQL Server", Category: CategoryDatabase, Availability: Planned,
		ReadOnly: true, Scheduled: true, Incremental: true,
		Description: "Read-only Microsoft SQL Server connection."},
	{Kind: "bigquery", Label: "BigQuery", Category: CategoryWarehouse, Availability: Planned,
		ReadOnly: true, Scheduled: true, Incremental: true,
		Description: "Google BigQuery warehouse with partition-aware incremental sync."},
	{Kind: "snowflake", Label: "Snowflake", Category: CategoryWarehouse, Availability: Planned,
		ReadOnly: true, Scheduled: true, Incremental: true,
		Description: "Snowflake warehouse connection via a read-only role."},
	{Kind: "redshift", Label: "Amazon Redshift", Category: CategoryWarehouse, Availability: Planned,
		ReadOnly: true, Scheduled: true, Incremental: true,
		Description: "Amazon Redshift warehouse connection."},
	{Kind: "gsheets", Label: "Google Sheets", Category: CategorySheets, Availability: Planned,
		ReadOnly: true, Scheduled: true, Incremental: false,
		Description: "Import a Google Sheet as a dataset with scheduled refresh."},
	{Kind: "salesforce", Label: "Salesforce CRM", Category: CategorySaaS, Availability: Planned,
		ReadOnly: true, Scheduled: true, Incremental: true,
		Description: "Read-only Salesforce objects and reports."},
	{Kind: "quickbooks", Label: "QuickBooks", Category: CategorySaaS, Availability: Planned,
		ReadOnly: true, Scheduled: true, Incremental: true,
		Description: "Read-only QuickBooks accounting data."},
	{Kind: "stripe", Label: "Stripe", Category: CategorySaaS, Availability: Planned,
		ReadOnly: true, Scheduled: true, Incremental: true,
		Description: "Read-only Stripe payments / e-commerce data."},
	{Kind: "ga4", Label: "Google Analytics (GA4)", Category: CategorySaaS, Availability: Planned,
		ReadOnly: true, Scheduled: true, Incremental: true,
		Description: "Read-only GA4 product-analytics metrics."},
}

// IsImplemented reports whether a connector kind can be executed today.
func IsImplemented(kind string) bool {
	return kind == string(KindPostgres) || kind == string(KindFile)
}
