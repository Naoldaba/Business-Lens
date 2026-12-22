package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/id"
)

// Phase 14: governance & connectivity hardening store (docs/implementation_plan.md
// Phase 14; spec §4, §9). Owns the org governance policy, scheduled-sync bookkeeping
// and sync history, and column sensitivity classification.

// --- Governance settings -------------------------------------------------

// GovernanceSettings is an organization's governance policy. A missing row means
// the documented defaults apply (see GetGovernance).
type GovernanceSettings struct {
	RetentionDays       int       `json:"retention_days"`
	MaskingEnabled      bool      `json:"masking_enabled"`
	ExportEnabled       bool      `json:"export_enabled"`
	ApprovedSourceKinds []string  `json:"approved_source_kinds"`
	ApprovedModels      []string  `json:"approved_models"`
	UpdatedByName       string    `json:"updated_by_name,omitempty"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// GetGovernance returns the org's governance policy, or the defaults when none has
// been saved yet (masking on, export on, Postgres + file approved).
func (s *Store) GetGovernance(ctx context.Context, orgID, actorUserID string) (GovernanceSettings, error) {
	g := GovernanceSettings{
		MaskingEnabled: true, ExportEnabled: true,
		ApprovedSourceKinds: []string{"postgres", "file"}, ApprovedModels: []string{},
	}
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var kinds, models []byte
		err := tx.QueryRow(ctx,
			`SELECT g.retention_days, g.masking_enabled, g.export_enabled,
			        g.approved_source_kinds, g.approved_models,
			        coalesce(u.name, u.email, ''), g.updated_at
			 FROM governance_settings g
			 LEFT JOIN users u ON u.id = g.updated_by
			 WHERE g.organization_id = $1::uuid`, orgID).
			Scan(&g.RetentionDays, &g.MaskingEnabled, &g.ExportEnabled, &kinds, &models,
				&g.UpdatedByName, &g.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // defaults
		}
		if err != nil {
			return fmt.Errorf("store: get governance: %w", err)
		}
		_ = json.Unmarshal(kinds, &g.ApprovedSourceKinds)
		_ = json.Unmarshal(models, &g.ApprovedModels)
		return nil
	})
	return g, err
}

// UpsertGovernanceInput replaces the org's governance policy.
type UpsertGovernanceInput struct {
	OrgID, ActorUserID  string
	RetentionDays       int
	MaskingEnabled      bool
	ExportEnabled       bool
	ApprovedSourceKinds []string
	ApprovedModels      []string
	CorrelationID       string
}

func (s *Store) UpsertGovernance(ctx context.Context, in UpsertGovernanceInput) (GovernanceSettings, error) {
	if in.ApprovedSourceKinds == nil {
		in.ApprovedSourceKinds = []string{}
	}
	if in.ApprovedModels == nil {
		in.ApprovedModels = []string{}
	}
	kinds, _ := json.Marshal(in.ApprovedSourceKinds)
	models, _ := json.Marshal(in.ApprovedModels)
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO governance_settings
			   (organization_id, retention_days, masking_enabled, export_enabled,
			    approved_source_kinds, approved_models, updated_by, updated_at)
			 VALUES ($1::uuid, $2, $3, $4, $5::jsonb, $6::jsonb, $7::uuid, now())
			 ON CONFLICT (organization_id) DO UPDATE SET
			   retention_days = EXCLUDED.retention_days,
			   masking_enabled = EXCLUDED.masking_enabled,
			   export_enabled = EXCLUDED.export_enabled,
			   approved_source_kinds = EXCLUDED.approved_source_kinds,
			   approved_models = EXCLUDED.approved_models,
			   updated_by = EXCLUDED.updated_by,
			   updated_at = now()`,
			in.OrgID, in.RetentionDays, in.MaskingEnabled, in.ExportEnabled,
			string(kinds), string(models), in.ActorUserID); err != nil {
			return fmt.Errorf("store: upsert governance: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "governance.updated",
			ResourceType: "governance", ResourceID: in.OrgID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"masking_enabled": in.MaskingEnabled, "retention_days": in.RetentionDays},
		})
	})
	if err != nil {
		return GovernanceSettings{}, err
	}
	return s.GetGovernance(ctx, in.OrgID, in.ActorUserID)
}

// --- Column sensitivity --------------------------------------------------

// SensitiveColumn is a classified column, joined to its dataset/source for the
// governance overview.
type SensitiveColumn struct {
	DatasetID         string `json:"dataset_id"`
	DatasetName       string `json:"dataset_name"`
	SourceName        string `json:"source_name"`
	Column            string `json:"column"`
	DataType          string `json:"data_type"`
	Sensitivity       string `json:"sensitivity"`
	SensitivitySource string `json:"sensitivity_source"`
	Masking           string `json:"masking"`
}

// ListSensitiveColumns returns every column classified above 'none', across the
// org's datasets, so admins see the governance posture at a glance.
func (s *Store) ListSensitiveColumns(ctx context.Context, orgID, actorUserID string) ([]SensitiveColumn, error) {
	var out []SensitiveColumn
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT c.dataset_id::text, coalesce(d.display_name, d.table_name), coalesce(ds.name,''),
			        c.name, c.data_type, c.sensitivity, c.sensitivity_source, c.masking
			 FROM dataset_columns c
			 JOIN datasets d ON d.id = c.dataset_id
			 LEFT JOIN data_sources ds ON ds.id = d.source_id
			 WHERE c.sensitivity <> 'none'
			 ORDER BY ds.name, d.table_name, c.ordinal`)
		if err != nil {
			return fmt.Errorf("store: list sensitive columns: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var c SensitiveColumn
			if err := rows.Scan(&c.DatasetID, &c.DatasetName, &c.SourceName, &c.Column, &c.DataType,
				&c.Sensitivity, &c.SensitivitySource, &c.Masking); err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

// SetColumnSensitivity overrides a column's classification (sensitivity_source is
// stamped 'manual'), recording the admin decision in the audit log.
func (s *Store) SetColumnSensitivity(ctx context.Context, orgID, actorUserID, datasetID, column, sensitivity, masking, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE dataset_columns
			 SET sensitivity = $3, masking = $4, sensitivity_source = 'manual'
			 WHERE dataset_id = $1::uuid AND name = $2`,
			datasetID, column, sensitivity, masking)
		if err != nil {
			return fmt.Errorf("store: set column sensitivity: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "governance.column_classified",
			ResourceType: "dataset_column", ResourceID: datasetID, CorrelationID: correlationID,
			Metadata: map[string]any{"column": column, "sensitivity": sensitivity, "masking": masking},
		})
	})
}

// MaskingByDataset returns the masking strategy for each sensitive column of a
// dataset (column name → masking), so the server can mask sample rows before they
// leave the Go plane. Only columns with masking <> 'none' are returned.
func (s *Store) MaskingByDataset(ctx context.Context, orgID, actorUserID, datasetID string) (map[string]string, error) {
	out := map[string]string{}
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT name, masking FROM dataset_columns
			 WHERE dataset_id = $1::uuid AND masking <> 'none'`, datasetID)
		if err != nil {
			return fmt.Errorf("store: masking by dataset: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var name, masking string
			if err := rows.Scan(&name, &masking); err != nil {
				return err
			}
			out[name] = masking
		}
		return rows.Err()
	})
	return out, err
}

// --- Sync schedule & history ---------------------------------------------

// DueSourceSync is the minimal shape the cross-tenant sync scheduler needs.
type DueSourceSync struct {
	ID          string
	OrgID       string
	ActorUserID string
	Kind        string
	SyncMode    string
}

// SourceSync is one recorded sync run.
type SourceSync struct {
	ID            string     `json:"id"`
	Trigger       string     `json:"trigger"`
	Mode          string     `json:"mode"`
	Status        string     `json:"status"`
	DatasetsCount int        `json:"datasets_count"`
	RowsCount     int64      `json:"rows_count"`
	Message       string     `json:"message,omitempty"`
	StartedAt     time.Time  `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

// UpdateSyncSchedule sets a source's sync cadence/mode and next run time.
func (s *Store) UpdateSyncSchedule(ctx context.Context, orgID, actorUserID, sourceID, cadence, mode string, nextRunAt *time.Time, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE data_sources
			 SET sync_cadence = $2, sync_mode = $3, next_sync_at = $4, updated_at = now()
			 WHERE id = $1::uuid`, sourceID, cadence, mode, nextRunAt)
		if err != nil {
			return fmt.Errorf("store: update sync schedule: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "source.sync_scheduled",
			ResourceType: "data_source", ResourceID: sourceID, CorrelationID: correlationID,
			Metadata: map[string]any{"cadence": cadence, "mode": mode},
		})
	})
}

// StartSourceSync records the start of a sync run and returns its id.
func (s *Store) StartSourceSync(ctx context.Context, orgID, actorUserID, sourceID, trigger, mode string) (string, error) {
	syncID := id.NewUUID()
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`INSERT INTO source_syncs (id, organization_id, source_id, trigger, mode, status)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, 'running')`,
			syncID, orgID, sourceID, trigger, mode)
		if err != nil {
			return fmt.Errorf("store: start source sync: %w", err)
		}
		return nil
	})
	return syncID, err
}

// FinishSourceSync records the outcome of a sync run and advances the source's
// next_sync_at (nil leaves it unchanged).
func (s *Store) FinishSourceSync(ctx context.Context, orgID, actorUserID, syncID, sourceID, status string,
	datasets int, rows int64, message string, nextRunAt *time.Time, advance bool, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`UPDATE source_syncs
			 SET status = $2, datasets_count = $3, rows_count = $4, message = $5, finished_at = now()
			 WHERE id = $1::uuid`, syncID, status, datasets, rows, message); err != nil {
			return fmt.Errorf("store: finish source sync: %w", err)
		}
		if advance {
			if _, err := tx.Exec(ctx,
				`UPDATE data_sources SET last_synced_at = now(), next_sync_at = $2, updated_at = now()
				 WHERE id = $1::uuid`, sourceID, nextRunAt); err != nil {
				return fmt.Errorf("store: advance source sync: %w", err)
			}
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "source.synced",
			ResourceType: "data_source", ResourceID: sourceID, CorrelationID: correlationID,
			Metadata: map[string]any{"status": status, "datasets": datasets, "rows": rows, "trigger": "scheduled"},
		})
	})
}

// ListSourceSyncs returns a source's recent sync history.
func (s *Store) ListSourceSyncs(ctx context.Context, orgID, actorUserID, sourceID string, limit int) ([]SourceSync, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []SourceSync
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT id::text, trigger, mode, status, datasets_count, rows_count, message, started_at, finished_at
			 FROM source_syncs WHERE source_id = $1::uuid ORDER BY started_at DESC LIMIT $2`,
			sourceID, limit)
		if err != nil {
			return fmt.Errorf("store: list source syncs: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var sy SourceSync
			if err := rows.Scan(&sy.ID, &sy.Trigger, &sy.Mode, &sy.Status, &sy.DatasetsCount,
				&sy.RowsCount, &sy.Message, &sy.StartedAt, &sy.FinishedAt); err != nil {
				return err
			}
			out = append(out, sy)
		}
		return rows.Err()
	})
	return out, err
}

// DueSourceSyncs reads scheduled sources whose next sync is due, across all tenants
// (bypass-scoped), each paired with its creator to act as.
func (s *Store) DueSourceSyncs(ctx context.Context, limit int) ([]DueSourceSync, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var out []DueSourceSync
	err := s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT id::text, organization_id::text, coalesce(created_by::text,''), kind, sync_mode
			 FROM data_sources
			 WHERE sync_cadence <> 'manual' AND next_sync_at IS NOT NULL AND next_sync_at <= now()
			 ORDER BY next_sync_at LIMIT $1`, limit)
		if err != nil {
			return fmt.Errorf("store: due source syncs: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var d DueSourceSync
			if err := rows.Scan(&d.ID, &d.OrgID, &d.ActorUserID, &d.Kind, &d.SyncMode); err != nil {
				return err
			}
			if d.ActorUserID != "" {
				out = append(out, d)
			}
		}
		return rows.Err()
	})
	return out, err
}
