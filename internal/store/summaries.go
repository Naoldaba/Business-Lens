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

// Phase 8: AI weekly summaries (docs/implementation_plan.md Phase 8; spec §3.G
// subset, §7.8). A weekly summary digests the org's KPI performance over a
// comparison period. Its payload holds the per-metric figures and source
// references the prose is built from, so every statement cites its data (spec §4).

// WeeklySummary is a grounded, evidence-cited digest for one period.
type WeeklySummary struct {
	ID          string          `json:"id"`
	PeriodStart time.Time       `json:"period_start"`
	PeriodEnd   time.Time       `json:"period_end"`
	Headline    string          `json:"headline"`
	Summary     string          `json:"summary"`
	Payload     json.RawMessage `json:"payload,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
}

// UpsertWeeklySummaryInput is one generated summary.
type UpsertWeeklySummaryInput struct {
	OrgID         string
	ActorUserID   string
	PeriodStart   time.Time
	PeriodEnd     time.Time
	Headline      string
	Summary       string
	Payload       []byte
	CorrelationID string
}

// UpsertWeeklySummary stores a summary for a period, replacing any existing one
// for that period (one summary per org per week), and audits it.
func (s *Store) UpsertWeeklySummary(ctx context.Context, in UpsertWeeklySummaryInput) (WeeklySummary, error) {
	sumID := id.NewUUID()
	payload := in.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	var ws WeeklySummary
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`INSERT INTO weekly_summaries
			   (id, organization_id, period_start, period_end, headline, summary, payload, created_by)
			 VALUES ($1::uuid, $2::uuid, $3::date, $4::date, $5, $6, $7::jsonb, $8::uuid)
			 ON CONFLICT (organization_id, period_start) DO UPDATE
			   SET period_end = EXCLUDED.period_end, headline = EXCLUDED.headline,
			       summary = EXCLUDED.summary, payload = EXCLUDED.payload,
			       created_by = EXCLUDED.created_by, created_at = now()
			 RETURNING id::text, period_start, period_end, headline, summary, payload, created_at`,
			sumID, in.OrgID, in.PeriodStart, in.PeriodEnd, in.Headline, in.Summary,
			string(payload), in.ActorUserID,
		).Scan(&ws.ID, &ws.PeriodStart, &ws.PeriodEnd, &ws.Headline, &ws.Summary, &ws.Payload, &ws.CreatedAt)
		if err != nil {
			return fmt.Errorf("store: upsert weekly summary: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "summary.generated",
			ResourceType: "weekly_summary", ResourceID: ws.ID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"period_start": in.PeriodStart.Format("2006-01-02")},
		})
	})
	if err != nil {
		return WeeklySummary{}, err
	}
	return ws, nil
}

// LatestWeeklySummary returns the most recent summary, or ErrNotFound if none.
func (s *Store) LatestWeeklySummary(ctx context.Context, orgID, actorUserID string) (WeeklySummary, error) {
	var ws WeeklySummary
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`SELECT id::text, period_start, period_end, headline, summary, payload, created_at
			 FROM weekly_summaries
			 ORDER BY period_start DESC
			 LIMIT 1`).Scan(&ws.ID, &ws.PeriodStart, &ws.PeriodEnd, &ws.Headline,
			&ws.Summary, &ws.Payload, &ws.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return WeeklySummary{}, err
	}
	return ws, nil
}

// WeeklySummaryExists reports whether a summary already exists for a period —
// the scheduler uses it to avoid regenerating the same week.
func (s *Store) WeeklySummaryExists(ctx context.Context, orgID, actorUserID string, periodStart time.Time) (bool, error) {
	var exists bool
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM weekly_summaries WHERE period_start = $1::date)`,
			periodStart).Scan(&exists)
	})
	return exists, err
}
