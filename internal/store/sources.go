package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/governance"
	"github.com/business-lens/business-lens/internal/id"
)

// --- Domain types -------------------------------------------------------

// DataSource is a connected database or an imported-file collection (Phase 2).
// Credentials are never exposed here — only the non-secret connection metadata.
type DataSource struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Kind         string     `json:"kind"`   // postgres | file
	Status       string     `json:"status"` // pending | connected | error
	Host         string     `json:"host,omitempty"`
	Port         int        `json:"port,omitempty"`
	Database     string     `json:"database,omitempty"`
	DBUsername   string     `json:"db_username,omitempty"`
	SSLMode      string     `json:"ssl_mode,omitempty"`
	LastError    string     `json:"last_error,omitempty"`
	LastTestedAt *time.Time `json:"last_tested_at,omitempty"`
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty"`
	// Phase 14 scheduled sync: cadence (manual|hourly|daily|weekly), mode
	// (full|incremental), and the next scheduled run.
	SyncCadence  string     `json:"sync_cadence,omitempty"`
	SyncMode     string     `json:"sync_mode,omitempty"`
	NextSyncAt   *time.Time `json:"next_sync_at,omitempty"`
	DatasetCount int        `json:"dataset_count"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// Dataset is a discovered table/view or an imported file.
type Dataset struct {
	ID          string          `json:"id"`
	SourceID    string          `json:"source_id"`
	SchemaName  string          `json:"schema_name,omitempty"`
	TableName   string          `json:"table_name"`
	DisplayName string          `json:"display_name,omitempty"`
	Kind        string          `json:"kind"`
	RowCount    *int64          `json:"row_count,omitempty"`
	Quality     map[string]any  `json:"quality,omitempty"`
	Columns     []DatasetColumn `json:"columns,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
}

// DatasetColumn is one discovered/inferred column with its profile.
type DatasetColumn struct {
	Name          string   `json:"name"`
	Ordinal       int      `json:"ordinal"`
	DataType      string   `json:"data_type"`
	SourceType    string   `json:"source_type,omitempty"`
	Nullable      bool     `json:"nullable"`
	IsPrimaryKey  bool     `json:"is_primary_key"`
	ReferencesID  string   `json:"references_dataset,omitempty"`
	ReferencesCol string   `json:"references_column,omitempty"`
	NullCount     *int64   `json:"null_count,omitempty"`
	DistinctCount *int64   `json:"distinct_count,omitempty"`
	SampleValues  []string `json:"sample_values,omitempty"`
	QualityFlags  []string `json:"quality_flags,omitempty"`
	// Phase 14 governance: data-sensitivity class + masking strategy.
	Sensitivity string `json:"sensitivity,omitempty"`
	Masking     string `json:"masking,omitempty"`
}

// DatasetRelationship is a discovered foreign-key relationship, resolved to
// dataset ids.
type DatasetRelationship struct {
	ConstraintName string `json:"constraint_name,omitempty"`
	FromDataset    string `json:"from_dataset"`
	FromColumn     string `json:"from_column"`
	ToDataset      string `json:"to_dataset"`
	ToColumn       string `json:"to_column"`
}

// --- Discovery input (built by the server from a connector/file parse) ---

// DiscoveredColumn is a column to persist, schema plus optional profile.
type DiscoveredColumn struct {
	Name          string
	Ordinal       int
	DataType      string
	SourceType    string
	Nullable      bool
	IsPrimaryKey  bool
	NullCount     *int64
	DistinctCount *int64
	SampleValues  []string
	QualityFlags  []string
}

// DiscoveredDataset is a table/view/file to persist.
type DiscoveredDataset struct {
	SchemaName   string
	TableName    string
	DisplayName  string
	Kind         string
	RowCount     *int64
	QualityFlags []string
	ProfiledRows int
	Columns      []DiscoveredColumn
}

// DiscoveredRelationship is an FK to persist, named by (schema, table, column).
type DiscoveredRelationship struct {
	ConstraintName string
	FromSchema     string
	FromTable      string
	FromColumn     string
	ToSchema       string
	ToTable        string
	ToColumn       string
}

// Discovery is the full set of datasets and relationships for one source.
type Discovery struct {
	Datasets      []DiscoveredDataset
	Relationships []DiscoveredRelationship
}

// --- Create & persist ----------------------------------------------------

// CreateDataSourceInput creates a source row. credentials is the already
// envelope-encrypted secret blob (nil for file sources).
type CreateDataSourceInput struct {
	OrgID         string
	ActorUserID   string
	Name          string
	Kind          string
	Host          string
	Port          int
	Database      string
	DBUsername    string
	SSLMode       string
	Credentials   []byte
	CorrelationID string
}

// CreateDataSource inserts a new source (status pending) and audits it.
func (s *Store) CreateDataSource(ctx context.Context, in CreateDataSourceInput) (DataSource, error) {
	sourceID := id.NewUUID()
	var ds DataSource
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`INSERT INTO data_sources
			   (id, organization_id, name, kind, status, host, port,
			    database_name, db_username, ssl_mode, credentials, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, 'pending', $5, $6, $7, $8, $9, $10, $11::uuid)
			 RETURNING id::text, name, kind, status, host, port, database_name,
			           db_username, ssl_mode, created_at, updated_at`,
			sourceID, in.OrgID, in.Name, in.Kind, in.Host, in.Port,
			in.Database, in.DBUsername, in.SSLMode, in.Credentials, in.ActorUserID,
		).Scan(&ds.ID, &ds.Name, &ds.Kind, &ds.Status, &ds.Host, &ds.Port,
			&ds.Database, &ds.DBUsername, &ds.SSLMode, &ds.CreatedAt, &ds.UpdatedAt)
		if err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: a source named %q already exists", ErrConflict, in.Name)
			}
			return fmt.Errorf("store: insert data source: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "source.created",
			ResourceType: "data_source", ResourceID: sourceID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"name": in.Name, "kind": in.Kind},
		})
	})
	if err != nil {
		return DataSource{}, err
	}
	return ds, nil
}

// Credentials returns the decrypted-ready (still-encrypted) credential blob for
// a source, scoped to the caller's org. The caller decrypts with the service
// cipher. Returns ErrNotFound if the source does not exist in the tenant.
func (s *Store) Credentials(ctx context.Context, orgID, actorUserID, sourceID string) ([]byte, error) {
	var blob []byte
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT credentials FROM data_sources WHERE id = $1::uuid`, sourceID,
		).Scan(&blob)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: load credentials: %w", err)
	}
	if blob == nil {
		return nil, ErrNotFound
	}
	return blob, nil
}

// SetSourceStatus records the outcome of a connection test (connected/error)
// and audits it.
func (s *Store) SetSourceStatus(ctx context.Context, orgID, actorUserID, sourceID, status, lastErr, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE data_sources
			 SET status = $2, last_error = $3, last_tested_at = now(), updated_at = now()
			 WHERE id = $1::uuid`,
			sourceID, status, lastErr,
		)
		if err != nil {
			return fmt.Errorf("store: set source status: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "source.tested",
			ResourceType: "data_source", ResourceID: sourceID, CorrelationID: correlationID,
			Metadata: map[string]any{"status": status},
		})
	})
}

// SaveDiscoveredSchema replaces the catalog (datasets, columns, relationships)
// for a source with a freshly discovered one, marks the source connected, and
// audits the sync. Replacing wholesale keeps the catalog an exact reflection of
// the source at the last successful introspection.
func (s *Store) SaveDiscoveredSchema(ctx context.Context, orgID, actorUserID, sourceID string, disc Discovery, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		// Confirm the source belongs to the tenant before touching anything.
		var exists bool
		if err := tx.QueryRow(ctx,
			`SELECT true FROM data_sources WHERE id = $1::uuid`, sourceID,
		).Scan(&exists); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("store: load source: %w", err)
		}

		// Clear the previous discovery (datasets cascade to columns/rels/rows).
		if _, err := tx.Exec(ctx,
			`DELETE FROM datasets WHERE source_id = $1::uuid`, sourceID); err != nil {
			return fmt.Errorf("store: clear datasets: %w", err)
		}

		idByTable := make(map[string]string, len(disc.Datasets))
		for _, d := range disc.Datasets {
			datasetID, err := insertDataset(ctx, tx, orgID, sourceID, d)
			if err != nil {
				return err
			}
			idByTable[tableRef(d.SchemaName, d.TableName)] = datasetID
		}

		for _, rel := range disc.Relationships {
			if err := insertRelationship(ctx, tx, orgID, sourceID, rel, idByTable); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx,
			`UPDATE data_sources
			 SET status = 'connected', last_error = '', last_synced_at = now(),
			     last_tested_at = now(), updated_at = now()
			 WHERE id = $1::uuid`, sourceID); err != nil {
			return fmt.Errorf("store: mark source connected: %w", err)
		}

		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "source.synced",
			ResourceType: "data_source", ResourceID: sourceID, CorrelationID: correlationID,
			Metadata: map[string]any{"datasets": len(disc.Datasets)},
		})
	})
}

func tableRef(schema, name string) string { return schema + "\x00" + name }

func insertDataset(ctx context.Context, tx pgx.Tx, orgID, sourceID string, d DiscoveredDataset) (string, error) {
	datasetID := id.NewUUID()
	quality := map[string]any{"flags": orEmpty(d.QualityFlags)}
	if d.ProfiledRows > 0 {
		quality["profiled_rows"] = d.ProfiledRows
	}
	qJSON, _ := json.Marshal(quality)
	display := d.DisplayName
	if display == "" {
		display = d.TableName
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO datasets
		   (id, organization_id, source_id, schema_name, table_name, display_name,
		    kind, row_count, quality)
		 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9::jsonb)`,
		datasetID, orgID, sourceID, d.SchemaName, d.TableName, display,
		d.Kind, d.RowCount, string(qJSON),
	); err != nil {
		return "", fmt.Errorf("store: insert dataset %q: %w", d.TableName, err)
	}
	for _, c := range d.Columns {
		sampleJSON, _ := json.Marshal(orEmpty(c.SampleValues))
		flagsJSON, _ := json.Marshal(orEmpty(c.QualityFlags))
		// Phase 14: auto-classify the column's data sensitivity at discovery
		// (deterministic, Go-plane heuristic). An admin can override later; this
		// only ever sets the initial 'auto' classification (spec §4).
		cls := governance.Classify(c.Name, c.DataType)
		if _, err := tx.Exec(ctx,
			`INSERT INTO dataset_columns
			   (id, organization_id, dataset_id, ordinal, name, data_type, source_type,
			    nullable, is_primary_key, null_count, distinct_count, sample_values, quality_flags,
			    sensitivity, masking, sensitivity_source)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb, $13::jsonb,
			         $14, $15, 'auto')`,
			id.NewUUID(), orgID, datasetID, c.Ordinal, c.Name, c.DataType, c.SourceType,
			c.Nullable, c.IsPrimaryKey, c.NullCount, c.DistinctCount, string(sampleJSON), string(flagsJSON),
			string(cls.Sensitivity), string(cls.Masking),
		); err != nil {
			return "", fmt.Errorf("store: insert column %q: %w", c.Name, err)
		}
	}
	return datasetID, nil
}

func insertRelationship(ctx context.Context, tx pgx.Tx, orgID, sourceID string, rel DiscoveredRelationship, idByTable map[string]string) error {
	fromID, ok := idByTable[tableRef(rel.FromSchema, rel.FromTable)]
	if !ok {
		return nil // referencing a table outside the discovered set; skip
	}
	toID, ok := idByTable[tableRef(rel.ToSchema, rel.ToTable)]
	if !ok {
		return nil
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO dataset_relationships
		   (id, organization_id, source_id, constraint_name,
		    from_dataset, from_column, to_dataset, to_column)
		 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5::uuid, $6, $7::uuid, $8)`,
		id.NewUUID(), orgID, sourceID, rel.ConstraintName,
		fromID, rel.FromColumn, toID, rel.ToColumn,
	); err != nil {
		return fmt.Errorf("store: insert relationship: %w", err)
	}
	// Annotate the referencing column so a column view shows its FK target.
	if _, err := tx.Exec(ctx,
		`UPDATE dataset_columns SET references_dataset = $3::uuid, references_column = $4
		 WHERE dataset_id = $1::uuid AND name = $2`,
		fromID, rel.FromColumn, toID, rel.ToColumn,
	); err != nil {
		return fmt.Errorf("store: annotate fk column: %w", err)
	}
	return nil
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// --- File import ---------------------------------------------------------

// ImportFileInput creates a file source and its single dataset with rows.
type ImportFileInput struct {
	OrgID         string
	ActorUserID   string
	SourceName    string
	Dataset       DiscoveredDataset
	Rows          [][]any // typed cell values aligned to Dataset.Columns
	CorrelationID string
}

// ImportFile creates a file-kind source, one dataset, its columns, and its rows
// in a single transaction, and audits the import.
func (s *Store) ImportFile(ctx context.Context, in ImportFileInput) (DataSource, Dataset, error) {
	sourceID := id.NewUUID()
	var src DataSource
	var out Dataset
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`INSERT INTO data_sources
			   (id, organization_id, name, kind, status, last_synced_at, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, 'file', 'connected', now(), $4::uuid)
			 RETURNING id::text, name, kind, status, created_at, updated_at`,
			sourceID, in.OrgID, in.SourceName, in.ActorUserID,
		).Scan(&src.ID, &src.Name, &src.Kind, &src.Status, &src.CreatedAt, &src.UpdatedAt)
		if err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: a source named %q already exists", ErrConflict, in.SourceName)
			}
			return fmt.Errorf("store: insert file source: %w", err)
		}

		datasetID, err := insertDataset(ctx, tx, in.OrgID, sourceID, in.Dataset)
		if err != nil {
			return err
		}

		for i, row := range in.Rows {
			obj := make(map[string]any, len(in.Dataset.Columns))
			for c, col := range in.Dataset.Columns {
				if c < len(row) {
					obj[col.Name] = row[c]
				}
			}
			rowJSON, err := json.Marshal(obj)
			if err != nil {
				return fmt.Errorf("store: marshal row %d: %w", i, err)
			}
			if _, err := tx.Exec(ctx,
				`INSERT INTO dataset_rows (organization_id, dataset_id, row_index, data)
				 VALUES ($1::uuid, $2::uuid, $3, $4::jsonb)`,
				in.OrgID, datasetID, i, string(rowJSON),
			); err != nil {
				return fmt.Errorf("store: insert row %d: %w", i, err)
			}
		}

		out = Dataset{
			ID: datasetID, SourceID: sourceID, TableName: in.Dataset.TableName,
			DisplayName: in.Dataset.DisplayName, Kind: "file", RowCount: in.Dataset.RowCount,
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "source.file_imported",
			ResourceType: "data_source", ResourceID: sourceID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"name": in.SourceName, "rows": len(in.Rows)},
		})
	})
	if err != nil {
		return DataSource{}, Dataset{}, err
	}
	return src, out, nil
}

// --- Read ----------------------------------------------------------------

// ListDataSources returns the tenant's sources with their dataset counts.
func (s *Store) ListDataSources(ctx context.Context, orgID, actorUserID string) ([]DataSource, error) {
	var out []DataSource
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT ds.id::text, ds.name, ds.kind, ds.status, ds.host, ds.port,
			        ds.database_name, ds.db_username, ds.ssl_mode, ds.last_error,
			        ds.last_tested_at, ds.last_synced_at, ds.sync_cadence, ds.sync_mode, ds.next_sync_at,
			        ds.created_at, ds.updated_at,
			        (SELECT count(*) FROM datasets d WHERE d.source_id = ds.id)
			 FROM data_sources ds
			 WHERE ds.organization_id = $1::uuid
			 ORDER BY ds.created_at DESC`,
			orgID,
		)
		if err != nil {
			return fmt.Errorf("store: list sources: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var d DataSource
			if err := rows.Scan(&d.ID, &d.Name, &d.Kind, &d.Status, &d.Host, &d.Port,
				&d.Database, &d.DBUsername, &d.SSLMode, &d.LastError,
				&d.LastTestedAt, &d.LastSyncedAt, &d.SyncCadence, &d.SyncMode, &d.NextSyncAt,
				&d.CreatedAt, &d.UpdatedAt, &d.DatasetCount); err != nil {
				return fmt.Errorf("store: scan source: %w", err)
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

// DataSourceDetail is a source with its full discovered catalog.
type DataSourceDetail struct {
	Source        DataSource            `json:"source"`
	Datasets      []Dataset             `json:"datasets"`
	Relationships []DatasetRelationship `json:"relationships"`
}

// DataSourceByID returns a source with its datasets (and their columns) and
// relationships, scoped to the tenant.
func (s *Store) DataSourceByID(ctx context.Context, orgID, actorUserID, sourceID string) (DataSourceDetail, error) {
	var detail DataSourceDetail
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		d := &detail.Source
		err := tx.QueryRow(ctx,
			`SELECT id::text, name, kind, status, host, port, database_name, db_username,
			        ssl_mode, last_error, last_tested_at, last_synced_at, sync_cadence, sync_mode, next_sync_at,
			        created_at, updated_at,
			        (SELECT count(*) FROM datasets ds WHERE ds.source_id = data_sources.id)
			 FROM data_sources WHERE id = $1::uuid`,
			sourceID,
		).Scan(&d.ID, &d.Name, &d.Kind, &d.Status, &d.Host, &d.Port, &d.Database,
			&d.DBUsername, &d.SSLMode, &d.LastError, &d.LastTestedAt, &d.LastSyncedAt,
			&d.SyncCadence, &d.SyncMode, &d.NextSyncAt,
			&d.CreatedAt, &d.UpdatedAt, &d.DatasetCount)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: source by id: %w", err)
		}

		datasets, err := loadDatasets(ctx, tx, sourceID)
		if err != nil {
			return err
		}
		detail.Datasets = datasets

		rels, err := loadRelationships(ctx, tx, sourceID)
		if err != nil {
			return err
		}
		detail.Relationships = rels
		return nil
	})
	if err != nil {
		return DataSourceDetail{}, err
	}
	return detail, nil
}

func loadDatasets(ctx context.Context, tx pgx.Tx, sourceID string) ([]Dataset, error) {
	rows, err := tx.Query(ctx,
		`SELECT id::text, schema_name, table_name, display_name, kind, row_count, quality, created_at
		 FROM datasets WHERE source_id = $1::uuid
		 ORDER BY schema_name, table_name`,
		sourceID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: load datasets: %w", err)
	}
	defer rows.Close()

	var datasets []Dataset
	for rows.Next() {
		var d Dataset
		var qJSON []byte
		if err := rows.Scan(&d.ID, &d.SchemaName, &d.TableName, &d.DisplayName, &d.Kind,
			&d.RowCount, &qJSON, &d.CreatedAt); err != nil {
			return nil, fmt.Errorf("store: scan dataset: %w", err)
		}
		d.SourceID = sourceID
		if len(qJSON) > 0 {
			_ = json.Unmarshal(qJSON, &d.Quality)
		}
		datasets = append(datasets, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	byID := make(map[string]*Dataset, len(datasets))
	for i := range datasets {
		byID[datasets[i].ID] = &datasets[i]
	}

	// Attach columns.
	colRows, err := tx.Query(ctx,
		`SELECT c.dataset_id::text, c.name, c.ordinal, c.data_type, c.source_type,
		        c.nullable, c.is_primary_key, coalesce(c.references_dataset::text,''),
		        c.references_column, c.null_count, c.distinct_count, c.sample_values, c.quality_flags,
		        c.sensitivity, c.masking
		 FROM dataset_columns c
		 JOIN datasets d ON d.id = c.dataset_id
		 WHERE d.source_id = $1::uuid
		 ORDER BY c.ordinal`,
		sourceID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: load columns: %w", err)
	}
	defer colRows.Close()
	for colRows.Next() {
		var datasetID string
		var c DatasetColumn
		var sampleJSON, flagsJSON []byte
		if err := colRows.Scan(&datasetID, &c.Name, &c.Ordinal, &c.DataType, &c.SourceType,
			&c.Nullable, &c.IsPrimaryKey, &c.ReferencesID, &c.ReferencesCol,
			&c.NullCount, &c.DistinctCount, &sampleJSON, &flagsJSON,
			&c.Sensitivity, &c.Masking); err != nil {
			return nil, fmt.Errorf("store: scan column: %w", err)
		}
		_ = json.Unmarshal(sampleJSON, &c.SampleValues)
		_ = json.Unmarshal(flagsJSON, &c.QualityFlags)
		if d, ok := byID[datasetID]; ok {
			d.Columns = append(d.Columns, c)
		}
	}
	return datasets, colRows.Err()
}

func loadRelationships(ctx context.Context, tx pgx.Tx, sourceID string) ([]DatasetRelationship, error) {
	rows, err := tx.Query(ctx,
		`SELECT constraint_name, from_dataset::text, from_column, to_dataset::text, to_column
		 FROM dataset_relationships WHERE source_id = $1::uuid`,
		sourceID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: load relationships: %w", err)
	}
	defer rows.Close()
	var out []DatasetRelationship
	for rows.Next() {
		var r DatasetRelationship
		if err := rows.Scan(&r.ConstraintName, &r.FromDataset, &r.FromColumn, &r.ToDataset, &r.ToColumn); err != nil {
			return nil, fmt.Errorf("store: scan relationship: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DatasetSample returns up to limit stored rows of a file-imported dataset,
// scoped to the tenant, as column-name→value objects. Returns ErrNotFound if
// the dataset is not in the tenant.
func (s *Store) DatasetSample(ctx context.Context, orgID, actorUserID, datasetID string, limit int) ([]string, []map[string]any, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var columns []string
	var out []map[string]any
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx,
			`SELECT true FROM datasets WHERE id = $1::uuid`, datasetID).Scan(&exists); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("store: dataset lookup: %w", err)
		}
		colRows, err := tx.Query(ctx,
			`SELECT name FROM dataset_columns WHERE dataset_id = $1::uuid ORDER BY ordinal`, datasetID)
		if err != nil {
			return fmt.Errorf("store: sample columns: %w", err)
		}
		defer colRows.Close()
		for colRows.Next() {
			var n string
			if err := colRows.Scan(&n); err != nil {
				return err
			}
			columns = append(columns, n)
		}
		if err := colRows.Err(); err != nil {
			return err
		}

		rows, err := tx.Query(ctx,
			`SELECT data FROM dataset_rows WHERE dataset_id = $1::uuid ORDER BY row_index LIMIT $2`,
			datasetID, limit)
		if err != nil {
			return fmt.Errorf("store: sample rows: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var raw []byte
			if err := rows.Scan(&raw); err != nil {
				return err
			}
			var obj map[string]any
			if err := json.Unmarshal(raw, &obj); err != nil {
				return err
			}
			out = append(out, obj)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, nil, err
	}
	return columns, out, nil
}

// DatasetLocation returns a dataset's source id, qualified table, and the
// owning source's kind — enough to sample a live database table when the
// dataset has no stored rows (database sources are queried live, not ingested).
func (s *Store) DatasetLocation(ctx context.Context, orgID, actorUserID, datasetID string) (sourceID, schema, table, sourceKind string, err error) {
	err = s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		row := tx.QueryRow(ctx,
			`SELECT d.source_id::text, d.schema_name, d.table_name, s.kind
			 FROM datasets d JOIN data_sources s ON s.id = d.source_id
			 WHERE d.id = $1::uuid`, datasetID)
		if scanErr := row.Scan(&sourceID, &schema, &table, &sourceKind); scanErr != nil {
			if errors.Is(scanErr, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("store: dataset location: %w", scanErr)
		}
		return nil
	})
	return sourceID, schema, table, sourceKind, err
}

// DeleteDataSource removes a source (cascading to its catalog and rows) and
// audits the deletion.
func (s *Store) DeleteDataSource(ctx context.Context, orgID, actorUserID, sourceID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM data_sources WHERE id = $1::uuid`, sourceID)
		if err != nil {
			return fmt.Errorf("store: delete source: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "source.deleted",
			ResourceType: "data_source", ResourceID: sourceID, CorrelationID: correlationID,
		})
	})
}
