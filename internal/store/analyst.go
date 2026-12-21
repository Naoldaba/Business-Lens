package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// RunReadQuery executes a validated read-only SELECT against the application
// database within the caller's tenant scope, used for querying imported-file
// datasets (whose rows live in dataset_rows). It runs in an explicit read-only
// transaction so a write cannot occur even though this is the app's own
// database; the SQL has already passed the sqlgate safety check and references
// only tenant-scoped, RLS-protected data. Returns at most maxRows rows, flagging
// truncation when more exist.
func (s *Store) RunReadQuery(ctx context.Context, orgID, actorUserID, sql string, args []any, maxRows int) (cols []string, rows [][]any, truncated bool, elapsedMS int64, err error) {
	if maxRows <= 0 {
		maxRows = 500
	}
	start := time.Now()
	// A read-only transaction from the start: the app database itself rejects any
	// write, independent of the sqlgate check. The RLS scope GUCs are published
	// with set_config, which is permitted inside a read-only transaction.
	tx, e := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if e != nil {
		return nil, nil, false, time.Since(start).Milliseconds(), fmt.Errorf("store: begin read tx: %w", e)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, e := tx.Exec(ctx,
		`SELECT set_config('app.current_org', $1, true),
		        set_config('app.current_user', $2, true),
		        set_config('app.bypass_rls', '', true)`,
		orgID, actorUserID,
	); e != nil {
		return nil, nil, false, time.Since(start).Milliseconds(), fmt.Errorf("store: set scope: %w", e)
	}

	q, e := tx.Query(ctx, sql, args...)
	if e != nil {
		return nil, nil, false, time.Since(start).Milliseconds(), fmt.Errorf("store: run read query: %w", e)
	}
	defer q.Close()
	for _, fd := range q.FieldDescriptions() {
		cols = append(cols, string(fd.Name))
	}
	for q.Next() {
		if len(rows) >= maxRows {
			truncated = true
			break
		}
		vals, e := q.Values()
		if e != nil {
			return cols, rows, truncated, time.Since(start).Milliseconds(), fmt.Errorf("store: scan row: %w", e)
		}
		rows = append(rows, vals)
	}
	return cols, rows, truncated, time.Since(start).Milliseconds(), q.Err()
}

// RecordAudit appends one audit entry for a privileged action in its own
// transaction. It is the public entry point for subsystems (e.g. the analyst)
// that need to log an action they performed outside a store write of their own.
func (s *Store) RecordAudit(ctx context.Context, orgID, actorUserID, action, resourceType, resourceID, correlationID string, metadata map[string]any) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: action,
			ResourceType: resourceType, ResourceID: resourceID,
			CorrelationID: correlationID, Metadata: metadata,
		})
	})
}
