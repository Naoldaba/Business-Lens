package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/id"
)

// --- Domain types -------------------------------------------------------

// Metric is a governed KPI. Definition carries the CURRENT version's governed
// definition JSON (the metric definition language compiled by internal/semantic).
type Metric struct {
	ID             string          `json:"id"`
	MetricKey      string          `json:"metric_key"`
	DisplayName    string          `json:"display_name"`
	Description    string          `json:"description"`
	Status         string          `json:"status"`
	DatasetID      string          `json:"dataset_id,omitempty"`
	DatasetLabel   string          `json:"dataset_label,omitempty"`
	SourceID       string          `json:"source_id,omitempty"`
	SourceName     string          `json:"source_name,omitempty"`
	OwnerUserID    string          `json:"owner_user_id,omitempty"`
	OwnerName      string          `json:"owner_name,omitempty"`
	CurrentVersion int             `json:"current_version"`
	Definition     json.RawMessage `json:"definition,omitempty"`
	Synonyms       []string        `json:"synonyms,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

// MetricVersion is one immutable, inspectable definition in a metric's history.
type MetricVersion struct {
	Version       int             `json:"version"`
	Definition    json.RawMessage `json:"definition"`
	ChangeNote    string          `json:"change_note,omitempty"`
	CreatedByName string          `json:"created_by_name,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
}

// Dimension is a governed grouping attribute.
type Dimension struct {
	ID           string    `json:"id"`
	DimensionKey string    `json:"dimension_key"`
	DisplayName  string    `json:"display_name"`
	Description  string    `json:"description,omitempty"`
	DatasetID    string    `json:"dataset_id,omitempty"`
	DatasetLabel string    `json:"dataset_label,omitempty"`
	ColumnName   string    `json:"column_name,omitempty"`
	DataType     string    `json:"data_type,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// GlossaryTerm is a shared business definition, optionally linked to a metric.
type GlossaryTerm struct {
	ID         string    `json:"id"`
	Term       string    `json:"term"`
	Definition string    `json:"definition,omitempty"`
	MetricID   string    `json:"metric_id,omitempty"`
	MetricKey  string    `json:"metric_key,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// Synonym maps a natural-language phrase to a governed metric/dimension.
type Synonym struct {
	ID         string `json:"id"`
	Phrase     string `json:"phrase"`
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
}

// TermResolution is a candidate meaning for a natural-language phrase, used by
// Phase 4 NL→SQL to route terms to governed definitions rather than guessing.
type TermResolution struct {
	Phrase      string `json:"phrase"`
	TargetType  string `json:"target_type"` // metric | dimension
	TargetID    string `json:"target_id"`
	MetricKey   string `json:"metric_key,omitempty"`
	DisplayName string `json:"display_name"`
	Match       string `json:"match"` // synonym | key | name
}

// MetricResolution bundles a metric with its resolved base dataset so the
// caller (semantic.Compile / the analyst) can build read-only SQL. Columns maps
// column name -> logical type.
type MetricResolution struct {
	Metric      Metric
	DatasetKind string // table | view | file
	SchemaName  string
	TableName   string
	Columns     map[string]string
}

// --- Create & version ----------------------------------------------------

// CreateMetricInput creates a metric with its first version and optional
// synonyms. Definition must already be validated JSON (semantic.Validate).
type CreateMetricInput struct {
	OrgID         string
	ActorUserID   string
	MetricKey     string
	DisplayName   string
	Description   string
	DatasetID     string // may be empty
	Definition    []byte
	Status        string // defaults to draft
	ChangeNote    string
	Synonyms      []string
	CorrelationID string
}

// CreateMetric inserts a metric (version 1) and audits it.
func (s *Store) CreateMetric(ctx context.Context, in CreateMetricInput) (Metric, error) {
	metricID := id.NewUUID()
	status := in.Status
	if status == "" {
		status = "draft"
	}
	var m Metric
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		datasetArg := nullableUUID(in.DatasetID)
		err := tx.QueryRow(ctx,
			`INSERT INTO metrics
			   (id, organization_id, metric_key, display_name, description, status,
			    dataset_id, owner_user_id, current_version, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8::uuid, 1, $8::uuid)
			 RETURNING id::text, metric_key, display_name, description, status,
			           current_version, created_at, updated_at`,
			metricID, in.OrgID, in.MetricKey, in.DisplayName, in.Description, status,
			datasetArg, in.ActorUserID,
		).Scan(&m.ID, &m.MetricKey, &m.DisplayName, &m.Description, &m.Status,
			&m.CurrentVersion, &m.CreatedAt, &m.UpdatedAt)
		if err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: a metric with key %q already exists", ErrConflict, in.MetricKey)
			}
			return fmt.Errorf("store: insert metric: %w", err)
		}
		m.DatasetID = in.DatasetID
		m.Definition = json.RawMessage(in.Definition)

		if _, err := tx.Exec(ctx,
			`INSERT INTO metric_versions
			   (id, organization_id, metric_id, version, definition, change_note, created_by)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, 1, $4::jsonb, $5, $6::uuid)`,
			id.NewUUID(), in.OrgID, metricID, string(in.Definition), in.ChangeNote, in.ActorUserID,
		); err != nil {
			return fmt.Errorf("store: insert metric version: %w", err)
		}

		if err := replaceSynonyms(ctx, tx, in.OrgID, in.ActorUserID, "metric", metricID, in.Synonyms); err != nil {
			return err
		}
		m.Synonyms = normalizePhrases(in.Synonyms)

		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "metric.created",
			ResourceType: "metric", ResourceID: metricID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"metric_key": in.MetricKey, "status": status},
		})
	})
	if err != nil {
		return Metric{}, err
	}
	return m, nil
}

// UpdateMetricInput edits a metric's metadata and/or creates a new definition
// version. A non-nil Definition always creates a new version (reversible,
// auditable history); metadata-only edits do not.
type UpdateMetricInput struct {
	OrgID         string
	ActorUserID   string
	MetricID      string
	DisplayName   *string
	Description   *string
	DatasetID     *string
	Definition    []byte // nil => metadata-only
	ChangeNote    string
	Synonyms      *[]string // nil => leave synonyms unchanged
	CorrelationID string
}

// UpdateMetric applies metadata changes and, when a new Definition is supplied,
// appends a new version and advances the metric's current_version pointer.
func (s *Store) UpdateMetric(ctx context.Context, in UpdateMetricInput) (Metric, error) {
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var current int
		if err := tx.QueryRow(ctx,
			`SELECT current_version FROM metrics WHERE id = $1::uuid`, in.MetricID).Scan(&current); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("store: load metric: %w", err)
		}

		sets := []string{"updated_at = now()"}
		args := []any{in.MetricID}
		add := func(expr string, val any) {
			args = append(args, val)
			sets = append(sets, fmt.Sprintf("%s = $%d", expr, len(args)))
		}
		if in.DisplayName != nil {
			add("display_name", *in.DisplayName)
		}
		if in.Description != nil {
			add("description", *in.Description)
		}
		if in.DatasetID != nil {
			args = append(args, nullableUUID(*in.DatasetID))
			sets = append(sets, fmt.Sprintf("dataset_id = $%d::uuid", len(args)))
		}

		newVersion := current
		if in.Definition != nil {
			newVersion = current + 1
			if _, err := tx.Exec(ctx,
				`INSERT INTO metric_versions
				   (id, organization_id, metric_id, version, definition, change_note, created_by)
				 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5::jsonb, $6, $7::uuid)`,
				id.NewUUID(), in.OrgID, in.MetricID, newVersion, string(in.Definition),
				in.ChangeNote, in.ActorUserID,
			); err != nil {
				return fmt.Errorf("store: insert metric version: %w", err)
			}
			args = append(args, newVersion)
			sets = append(sets, fmt.Sprintf("current_version = $%d", len(args)))
		}

		q := fmt.Sprintf(`UPDATE metrics SET %s WHERE id = $1::uuid`, strings.Join(sets, ", "))
		if _, err := tx.Exec(ctx, q, args...); err != nil {
			return fmt.Errorf("store: update metric: %w", err)
		}

		if in.Synonyms != nil {
			if err := replaceSynonyms(ctx, tx, in.OrgID, in.ActorUserID, "metric", in.MetricID, *in.Synonyms); err != nil {
				return err
			}
		}

		action := "metric.updated"
		if in.Definition != nil {
			action = "metric.version_created"
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: action,
			ResourceType: "metric", ResourceID: in.MetricID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"version": newVersion},
		})
	})
	if err != nil {
		return Metric{}, err
	}
	return s.MetricByID(ctx, in.OrgID, in.ActorUserID, in.MetricID)
}

// SetMetricStatus publishes or archives a metric and audits it.
func (s *Store) SetMetricStatus(ctx context.Context, orgID, actorUserID, metricID, status, correlationID string) (Metric, error) {
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE metrics SET status = $2, updated_at = now() WHERE id = $1::uuid`, metricID, status)
		if err != nil {
			return fmt.Errorf("store: set metric status: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "metric.status_changed",
			ResourceType: "metric", ResourceID: metricID, CorrelationID: correlationID,
			Metadata: map[string]any{"status": status},
		})
	})
	if err != nil {
		return Metric{}, err
	}
	return s.MetricByID(ctx, orgID, actorUserID, metricID)
}

// RevertMetric restores a prior version's definition by appending it as a NEW
// version (history is append-only) and pointing current_version at it.
func (s *Store) RevertMetric(ctx context.Context, orgID, actorUserID, metricID string, toVersion int, correlationID string) (Metric, error) {
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var defJSON []byte
		var current int
		if err := tx.QueryRow(ctx,
			`SELECT current_version FROM metrics WHERE id = $1::uuid`, metricID).Scan(&current); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("store: load metric: %w", err)
		}
		if err := tx.QueryRow(ctx,
			`SELECT definition FROM metric_versions WHERE metric_id = $1::uuid AND version = $2`,
			metricID, toVersion).Scan(&defJSON); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: version %d", ErrNotFound, toVersion)
			}
			return fmt.Errorf("store: load version: %w", err)
		}
		next := current + 1
		if _, err := tx.Exec(ctx,
			`INSERT INTO metric_versions
			   (id, organization_id, metric_id, version, definition, change_note, created_by)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5::jsonb, $6, $7::uuid)`,
			id.NewUUID(), orgID, metricID, next, string(defJSON),
			fmt.Sprintf("reverted to v%d", toVersion), actorUserID,
		); err != nil {
			return fmt.Errorf("store: insert reverted version: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`UPDATE metrics SET current_version = $2, updated_at = now() WHERE id = $1::uuid`,
			metricID, next); err != nil {
			return fmt.Errorf("store: point to reverted version: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "metric.reverted",
			ResourceType: "metric", ResourceID: metricID, CorrelationID: correlationID,
			Metadata: map[string]any{"to_version": toVersion, "new_version": next},
		})
	})
	if err != nil {
		return Metric{}, err
	}
	return s.MetricByID(ctx, orgID, actorUserID, metricID)
}

// DeleteMetric removes a metric (and its versions) and audits it.
func (s *Store) DeleteMetric(ctx context.Context, orgID, actorUserID, metricID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM metrics WHERE id = $1::uuid`, metricID)
		if err != nil {
			return fmt.Errorf("store: delete metric: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "metric.deleted",
			ResourceType: "metric", ResourceID: metricID, CorrelationID: correlationID,
		})
	})
}

// --- Read ----------------------------------------------------------------

const metricSelect = `
	SELECT m.id::text, m.metric_key, m.display_name, m.description, m.status,
	       coalesce(m.dataset_id::text,''), coalesce(d.display_name, d.table_name, ''),
	       coalesce(ds.id::text,''), coalesce(ds.name,''),
	       coalesce(m.owner_user_id::text,''), coalesce(u.name, u.email, ''),
	       m.current_version, mv.definition, m.created_at, m.updated_at
	FROM metrics m
	LEFT JOIN datasets d ON d.id = m.dataset_id
	LEFT JOIN data_sources ds ON ds.id = d.source_id
	LEFT JOIN users u ON u.id = m.owner_user_id
	LEFT JOIN metric_versions mv ON mv.metric_id = m.id AND mv.version = m.current_version`

func scanMetric(row pgx.Row) (Metric, error) {
	var m Metric
	var def []byte
	if err := row.Scan(&m.ID, &m.MetricKey, &m.DisplayName, &m.Description, &m.Status,
		&m.DatasetID, &m.DatasetLabel, &m.SourceID, &m.SourceName,
		&m.OwnerUserID, &m.OwnerName, &m.CurrentVersion, &def,
		&m.CreatedAt, &m.UpdatedAt); err != nil {
		return Metric{}, err
	}
	m.Definition = json.RawMessage(def)
	return m, nil
}

// ListMetrics returns the tenant's metrics, newest first.
func (s *Store) ListMetrics(ctx context.Context, orgID, actorUserID string) ([]Metric, error) {
	var out []Metric
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, metricSelect+`
			ORDER BY m.created_at DESC`)
		if err != nil {
			return fmt.Errorf("store: list metrics: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			m, err := scanMetric(rows)
			if err != nil {
				return fmt.Errorf("store: scan metric: %w", err)
			}
			out = append(out, m)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return attachSynonyms(ctx, tx, out)
	})
	return out, err
}

// MetricByID returns a single metric with its current definition and synonyms.
func (s *Store) MetricByID(ctx context.Context, orgID, actorUserID, metricID string) (Metric, error) {
	var m Metric
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		m, err = scanMetric(tx.QueryRow(ctx, metricSelect+`
			WHERE m.id = $1::uuid`, metricID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: metric by id: %w", err)
		}
		one := []Metric{m}
		if err := attachSynonyms(ctx, tx, one); err != nil {
			return err
		}
		m = one[0]
		return nil
	})
	if err != nil {
		return Metric{}, err
	}
	return m, nil
}

// MetricVersions returns a metric's full version history, newest first.
func (s *Store) MetricVersions(ctx context.Context, orgID, actorUserID, metricID string) ([]MetricVersion, error) {
	var out []MetricVersion
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT mv.version, mv.definition, mv.change_note,
			        coalesce(u.name, u.email, ''), mv.created_at
			 FROM metric_versions mv
			 LEFT JOIN users u ON u.id = mv.created_by
			 WHERE mv.metric_id = $1::uuid
			 ORDER BY mv.version DESC`, metricID)
		if err != nil {
			return fmt.Errorf("store: metric versions: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var v MetricVersion
			var def []byte
			if err := rows.Scan(&v.Version, &def, &v.ChangeNote, &v.CreatedByName, &v.CreatedAt); err != nil {
				return fmt.Errorf("store: scan version: %w", err)
			}
			v.Definition = json.RawMessage(def)
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, err
}

// MetricResolutionByID returns a metric with its resolved base dataset (table
// reference parts and column types), so the caller can compile it to SQL.
func (s *Store) MetricResolutionByID(ctx context.Context, orgID, actorUserID, metricID string) (MetricResolution, error) {
	var res MetricResolution
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		m, err := scanMetric(tx.QueryRow(ctx, metricSelect+` WHERE m.id = $1::uuid`, metricID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: metric resolution: %w", err)
		}
		res.Metric = m
		if m.DatasetID == "" {
			return fmt.Errorf("%w: metric has no base dataset", ErrNotFound)
		}
		if err := tx.QueryRow(ctx,
			`SELECT kind, schema_name, table_name FROM datasets WHERE id = $1::uuid`, m.DatasetID).
			Scan(&res.DatasetKind, &res.SchemaName, &res.TableName); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: base dataset", ErrNotFound)
			}
			return fmt.Errorf("store: load base dataset: %w", err)
		}
		res.Columns, err = datasetColumnTypes(ctx, tx, m.DatasetID)
		return err
	})
	if err != nil {
		return MetricResolution{}, err
	}
	return res, nil
}

func datasetColumnTypes(ctx context.Context, tx pgx.Tx, datasetID string) (map[string]string, error) {
	rows, err := tx.Query(ctx,
		`SELECT name, data_type FROM dataset_columns WHERE dataset_id = $1::uuid`, datasetID)
	if err != nil {
		return nil, fmt.Errorf("store: load column types: %w", err)
	}
	defer rows.Close()
	cols := map[string]string{}
	for rows.Next() {
		var n, t string
		if err := rows.Scan(&n, &t); err != nil {
			return nil, err
		}
		cols[n] = t
	}
	return cols, rows.Err()
}

// --- Dimensions ----------------------------------------------------------

// CreateDimensionInput creates a governed dimension.
type CreateDimensionInput struct {
	OrgID, ActorUserID                     string
	DimensionKey, DisplayName, Description string
	DatasetID, ColumnName, DataType        string
	CorrelationID                          string
}

func (s *Store) CreateDimension(ctx context.Context, in CreateDimensionInput) (Dimension, error) {
	dimID := id.NewUUID()
	var d Dimension
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		dt := in.DataType
		if dt == "" {
			dt = "text"
		}
		err := tx.QueryRow(ctx,
			`INSERT INTO dimensions
			   (id, organization_id, dimension_key, display_name, description,
			    dataset_id, column_name, data_type, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9::uuid)
			 RETURNING id::text, dimension_key, display_name, description,
			           coalesce(dataset_id::text,''), column_name, data_type, created_at`,
			dimID, in.OrgID, in.DimensionKey, in.DisplayName, in.Description,
			nullableUUID(in.DatasetID), in.ColumnName, dt, in.ActorUserID,
		).Scan(&d.ID, &d.DimensionKey, &d.DisplayName, &d.Description,
			&d.DatasetID, &d.ColumnName, &d.DataType, &d.CreatedAt)
		if err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: a dimension with key %q already exists", ErrConflict, in.DimensionKey)
			}
			return fmt.Errorf("store: insert dimension: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "dimension.created",
			ResourceType: "dimension", ResourceID: dimID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"dimension_key": in.DimensionKey},
		})
	})
	if err != nil {
		return Dimension{}, err
	}
	return d, nil
}

func (s *Store) ListDimensions(ctx context.Context, orgID, actorUserID string) ([]Dimension, error) {
	var out []Dimension
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT dim.id::text, dim.dimension_key, dim.display_name, dim.description,
			        coalesce(dim.dataset_id::text,''), coalesce(d.display_name, d.table_name, ''),
			        dim.column_name, dim.data_type, dim.created_at
			 FROM dimensions dim
			 LEFT JOIN datasets d ON d.id = dim.dataset_id
			 ORDER BY dim.display_name`)
		if err != nil {
			return fmt.Errorf("store: list dimensions: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var d Dimension
			if err := rows.Scan(&d.ID, &d.DimensionKey, &d.DisplayName, &d.Description,
				&d.DatasetID, &d.DatasetLabel, &d.ColumnName, &d.DataType, &d.CreatedAt); err != nil {
				return fmt.Errorf("store: scan dimension: %w", err)
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

// --- Glossary ------------------------------------------------------------

func (s *Store) CreateGlossaryTerm(ctx context.Context, orgID, actorUserID, term, definition, metricID, correlationID string) (GlossaryTerm, error) {
	gID := id.NewUUID()
	var g GlossaryTerm
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`INSERT INTO glossary_terms (id, organization_id, term, definition, metric_id, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6::uuid)
			 RETURNING id::text, term, definition, coalesce(metric_id::text,''), created_at`,
			gID, orgID, term, definition, nullableUUID(metricID), actorUserID,
		).Scan(&g.ID, &g.Term, &g.Definition, &g.MetricID, &g.CreatedAt)
		if err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: a glossary term %q already exists", ErrConflict, term)
			}
			return fmt.Errorf("store: insert glossary term: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "glossary.created",
			ResourceType: "glossary_term", ResourceID: gID, CorrelationID: correlationID,
			Metadata: map[string]any{"term": term},
		})
	})
	if err != nil {
		return GlossaryTerm{}, err
	}
	return g, nil
}

func (s *Store) ListGlossary(ctx context.Context, orgID, actorUserID string) ([]GlossaryTerm, error) {
	var out []GlossaryTerm
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT g.id::text, g.term, g.definition, coalesce(g.metric_id::text,''),
			        coalesce(m.metric_key,''), g.created_at
			 FROM glossary_terms g
			 LEFT JOIN metrics m ON m.id = g.metric_id
			 ORDER BY lower(g.term)`)
		if err != nil {
			return fmt.Errorf("store: list glossary: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var g GlossaryTerm
			if err := rows.Scan(&g.ID, &g.Term, &g.Definition, &g.MetricID, &g.MetricKey, &g.CreatedAt); err != nil {
				return fmt.Errorf("store: scan glossary: %w", err)
			}
			out = append(out, g)
		}
		return rows.Err()
	})
	return out, err
}

// --- Synonyms & resolution ----------------------------------------------

// ResolveTerm returns candidate governed meanings for a natural-language phrase:
// exact synonym matches first, then metric key/name matches. Used by Phase 4
// NL→SQL to route terms to approved definitions (spec §10: never guess silently).
func (s *Store) ResolveTerm(ctx context.Context, orgID, actorUserID, phrase string) ([]TermResolution, error) {
	needle := strings.ToLower(strings.TrimSpace(phrase))
	if needle == "" {
		return nil, nil
	}
	var out []TermResolution
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT sy.phrase, sy.target_type, sy.target_id::text,
			        coalesce(m.metric_key,''), coalesce(m.display_name, dim.display_name, '')
			 FROM synonyms sy
			 LEFT JOIN metrics m ON m.id = sy.target_id AND sy.target_type = 'metric'
			 LEFT JOIN dimensions dim ON dim.id = sy.target_id AND sy.target_type = 'dimension'
			 WHERE lower(sy.phrase) = $1`, needle)
		if err != nil {
			return fmt.Errorf("store: resolve synonym: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var r TermResolution
			if err := rows.Scan(&r.Phrase, &r.TargetType, &r.TargetID, &r.MetricKey, &r.DisplayName); err != nil {
				return err
			}
			r.Match = "synonym"
			out = append(out, r)
		}
		if err := rows.Err(); err != nil {
			return err
		}

		// Direct metric key/name matches.
		mrows, err := tx.Query(ctx,
			`SELECT metric_key, id::text, display_name,
			        CASE WHEN lower(metric_key) = $1 THEN 'key' ELSE 'name' END
			 FROM metrics
			 WHERE lower(metric_key) = $1 OR lower(display_name) = $1`, needle)
		if err != nil {
			return fmt.Errorf("store: resolve metric: %w", err)
		}
		defer mrows.Close()
		for mrows.Next() {
			var r TermResolution
			r.TargetType = "metric"
			if err := mrows.Scan(&r.MetricKey, &r.TargetID, &r.DisplayName, &r.Match); err != nil {
				return err
			}
			r.Phrase = phrase
			out = append(out, r)
		}
		return mrows.Err()
	})
	return out, err
}

func (s *Store) ListSynonyms(ctx context.Context, orgID, actorUserID string) ([]Synonym, error) {
	var out []Synonym
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT id::text, phrase, target_type, target_id::text FROM synonyms ORDER BY lower(phrase)`)
		if err != nil {
			return fmt.Errorf("store: list synonyms: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var sy Synonym
			if err := rows.Scan(&sy.ID, &sy.Phrase, &sy.TargetType, &sy.TargetID); err != nil {
				return err
			}
			out = append(out, sy)
		}
		return rows.Err()
	})
	return out, err
}

// --- Helpers -------------------------------------------------------------

// replaceSynonyms replaces all synonyms pointing at a target with the given set.
func replaceSynonyms(ctx context.Context, tx pgx.Tx, orgID, actorUserID, targetType, targetID string, phrases []string) error {
	if _, err := tx.Exec(ctx,
		`DELETE FROM synonyms WHERE target_type = $1 AND target_id = $2::uuid`,
		targetType, targetID); err != nil {
		return fmt.Errorf("store: clear synonyms: %w", err)
	}
	for _, phrase := range normalizePhrases(phrases) {
		if _, err := tx.Exec(ctx,
			`INSERT INTO synonyms (id, organization_id, phrase, target_type, target_id, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5::uuid, $6::uuid)
			 ON CONFLICT (organization_id, phrase) DO NOTHING`,
			id.NewUUID(), orgID, phrase, targetType, targetID, actorUserID); err != nil {
			return fmt.Errorf("store: insert synonym: %w", err)
		}
	}
	return nil
}

// attachSynonyms loads each metric's synonyms in one query.
func attachSynonyms(ctx context.Context, tx pgx.Tx, metrics []Metric) error {
	if len(metrics) == 0 {
		return nil
	}
	byID := make(map[string]*Metric, len(metrics))
	ids := make([]string, 0, len(metrics))
	for i := range metrics {
		byID[metrics[i].ID] = &metrics[i]
		ids = append(ids, metrics[i].ID)
	}
	rows, err := tx.Query(ctx,
		`SELECT target_id::text, phrase FROM synonyms
		 WHERE target_type = 'metric' AND target_id = ANY($1::uuid[])
		 ORDER BY lower(phrase)`, ids)
	if err != nil {
		return fmt.Errorf("store: load synonyms: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var mid, phrase string
		if err := rows.Scan(&mid, &phrase); err != nil {
			return err
		}
		if m, ok := byID[mid]; ok {
			m.Synonyms = append(m.Synonyms, phrase)
		}
	}
	return rows.Err()
}

// normalizePhrases trims, lowercases, and de-duplicates phrases, dropping blanks.
func normalizePhrases(phrases []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range phrases {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// nullableUUID returns the id for binding, or nil when empty so the column is
// stored as NULL rather than an invalid empty-string cast.
func nullableUUID(v string) any {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return v
}
