package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// AuditEntry is a row of the append-only audit log.
type AuditEntry struct {
	ID             int64          `json:"id"`
	OrganizationID string         `json:"organization_id,omitempty"`
	ActorUserID    string         `json:"actor_user_id,omitempty"`
	Action         string         `json:"action"`
	ResourceType   string         `json:"resource_type,omitempty"`
	ResourceID     string         `json:"resource_id,omitempty"`
	CorrelationID  string         `json:"correlation_id,omitempty"`
	IP             string         `json:"ip,omitempty"`
	UserAgent      string         `json:"user_agent,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
}

// auditRecord is the write-side shape: the fields a caller supplies when
// recording an action. Timestamp and id are assigned by the database.
type auditRecord struct {
	OrgID         string
	ActorUserID   string
	Action        string
	ResourceType  string
	ResourceID    string
	CorrelationID string
	IP            string
	UserAgent     string
	Metadata      map[string]any
}

// insertAudit appends one entry inside the caller's transaction, so the audit
// record and the action it describes commit together (spec §4, §10). Empty
// org/actor ids are stored as NULL (e.g. a failed login before any org context).
func insertAudit(ctx context.Context, tx pgx.Tx, rec auditRecord) error {
	meta := rec.Metadata
	if meta == nil {
		meta = map[string]any{}
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("store: marshal audit metadata: %w", err)
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO audit_log
		   (organization_id, actor_user_id, action, resource_type,
		    resource_id, correlation_id, ip, user_agent, metadata)
		 VALUES
		   (NULLIF($1,'')::uuid, NULLIF($2,'')::uuid, $3, $4,
		    $5, $6, $7, $8, $9::jsonb)`,
		rec.OrgID, rec.ActorUserID, rec.Action, rec.ResourceType,
		rec.ResourceID, rec.CorrelationID, rec.IP, rec.UserAgent, string(metaJSON),
	)
	if err != nil {
		return fmt.Errorf("store: insert audit: %w", err)
	}
	return nil
}

// ListAudit returns recent audit entries for an organization, newest first.
func (s *Store) ListAudit(ctx context.Context, orgID, actorUserID string, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var out []AuditEntry
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT id, coalesce(organization_id::text,''), coalesce(actor_user_id::text,''),
			        action, resource_type, resource_id, correlation_id, ip, user_agent,
			        metadata, created_at
			 FROM audit_log
			 WHERE organization_id = $1::uuid
			 ORDER BY created_at DESC, id DESC
			 LIMIT $2`,
			orgID, limit,
		)
		if err != nil {
			return fmt.Errorf("store: query audit: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var e AuditEntry
			var metaJSON []byte
			if err := rows.Scan(&e.ID, &e.OrganizationID, &e.ActorUserID,
				&e.Action, &e.ResourceType, &e.ResourceID, &e.CorrelationID,
				&e.IP, &e.UserAgent, &metaJSON, &e.CreatedAt); err != nil {
				return fmt.Errorf("store: scan audit: %w", err)
			}
			if len(metaJSON) > 0 {
				_ = json.Unmarshal(metaJSON, &e.Metadata)
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}
