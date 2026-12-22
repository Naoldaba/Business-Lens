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

// Phase 9: automated insights & anomaly detection (docs/implementation_plan.md
// Phase 9; spec §3.E, §10).
//
// An insight is a detected statistical signal about a governed metric. It is
// always a hypothesis — recorded with is_hypothesis = true — so the surface can
// label it as a lead to investigate, never a confirmed cause (spec §10). A
// metric_target is a governed target/budget the detector compares actuals to.
//
// Insight writes are idempotent on (metric_id, kind, period_key): a signal that
// persists across sweeps within the same period is recorded once.

// --- Domain types -------------------------------------------------------

// Insight is one detected signal about a governed metric.
type Insight struct {
	ID             string          `json:"id"`
	MetricID       string          `json:"metric_id,omitempty"`
	MetricKey      string          `json:"metric_key,omitempty"`
	MetricName     string          `json:"metric_name,omitempty"`
	Kind           string          `json:"kind"`
	Severity       string          `json:"severity"`
	Headline       string          `json:"headline"`
	Detail         string          `json:"detail"`
	IsHypothesis   bool            `json:"is_hypothesis"`
	Status         string          `json:"status"`
	Payload        json.RawMessage `json:"payload,omitempty"`
	PeriodKey      string          `json:"period_key,omitempty"`
	DetectedAt     time.Time       `json:"detected_at"`
	ReviewedByName string          `json:"reviewed_by_name,omitempty"`
	ReviewedAt     *time.Time      `json:"reviewed_at,omitempty"`
}

// MetricTarget is a governed target/budget for a metric.
type MetricTarget struct {
	ID            string    `json:"id"`
	MetricID      string    `json:"metric_id"`
	MetricKey     string    `json:"metric_key,omitempty"`
	MetricName    string    `json:"metric_name,omitempty"`
	TargetValue   float64   `json:"target_value"`
	Comparison    string    `json:"comparison"` // gte | lte
	Note          string    `json:"note,omitempty"`
	CreatedByName string    `json:"created_by_name,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// --- Insights ------------------------------------------------------------

const insightSelect = `
	SELECT i.id::text, coalesce(i.metric_id::text,''), i.metric_key,
	       coalesce(m.display_name,''), i.kind, i.severity, i.headline, i.detail,
	       i.is_hypothesis, i.status, i.payload, i.period_key, i.detected_at,
	       coalesce(u.name, u.email, ''), i.reviewed_at
	FROM insights i
	LEFT JOIN metrics m ON m.id = i.metric_id
	LEFT JOIN users u ON u.id = i.reviewed_by`

func scanInsight(row pgx.Row) (Insight, error) {
	var i Insight
	err := row.Scan(&i.ID, &i.MetricID, &i.MetricKey, &i.MetricName, &i.Kind,
		&i.Severity, &i.Headline, &i.Detail, &i.IsHypothesis, &i.Status,
		&i.Payload, &i.PeriodKey, &i.DetectedAt, &i.ReviewedByName, &i.ReviewedAt)
	return i, err
}

// ListInsights returns the org's insights, newest first. status filters by
// lifecycle ("" => all); limit bounds the result.
func (s *Store) ListInsights(ctx context.Context, orgID, actorUserID, status string, limit int) ([]Insight, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var out []Insight
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		q := insightSelect
		args := []any{limit}
		if status != "" {
			q += ` WHERE i.status = $2`
			args = append(args, status)
		}
		q += ` ORDER BY i.detected_at DESC LIMIT $1`
		rows, err := tx.Query(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: list insights: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			ins, err := scanInsight(rows)
			if err != nil {
				return fmt.Errorf("store: scan insight: %w", err)
			}
			out = append(out, ins)
		}
		return rows.Err()
	})
	return out, err
}

// OpenInsightCount is the sidebar badge: open (unreviewed) insights.
func (s *Store) OpenInsightCount(ctx context.Context, orgID, actorUserID string) (int, error) {
	var n int
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT count(*) FROM insights WHERE status = 'open'`).Scan(&n)
	})
	return n, err
}

// SetInsightStatus moves an insight through triage (dismissed | confirmed |
// open), recording who reviewed it. Confirming a hypothesis is a human judgement,
// logged in the audit trail (spec §10).
func (s *Store) SetInsightStatus(ctx context.Context, orgID, actorUserID, insightID, status, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE insights SET status = $2,
			        reviewed_by = CASE WHEN $2 = 'open' THEN NULL ELSE $3::uuid END,
			        reviewed_at = CASE WHEN $2 = 'open' THEN NULL ELSE now() END
			 WHERE id = $1::uuid`, insightID, status, actorUserID)
		if err != nil {
			return fmt.Errorf("store: set insight status: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "insight.reviewed",
			ResourceType: "insight", ResourceID: insightID, CorrelationID: correlationID,
			Metadata: map[string]any{"status": status},
		})
	})
}

// RecordInsightInput is one detected signal to persist.
type RecordInsightInput struct {
	OrgID        string
	ActorUserID  string
	MetricID     string // "" for a cross-metric signal with no single owner
	MetricKey    string
	Kind         string
	Severity     string
	Headline     string
	Detail       string
	IsHypothesis bool
	Payload      []byte
	PeriodKey    string
}

// RecordInsight inserts a detected signal idempotently: a row already present for
// (metric_id, kind, period_key) is left untouched (it is the same recurring
// signal). It returns whether a NEW insight was created, so the caller can trigger
// anomaly alerts exactly once.
func (s *Store) RecordInsight(ctx context.Context, in RecordInsightInput) (created bool, err error) {
	payload := in.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	err = s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var newID string
		e := tx.QueryRow(ctx,
			`INSERT INTO insights
			   (id, organization_id, metric_id, metric_key, kind, severity, headline,
			    detail, is_hypothesis, payload, period_key)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, $11)
			 ON CONFLICT (metric_id, kind, period_key) DO NOTHING
			 RETURNING id::text`,
			id.NewUUID(), in.OrgID, nullableUUID(in.MetricID), in.MetricKey, in.Kind,
			in.Severity, in.Headline, in.Detail, in.IsHypothesis, string(payload), in.PeriodKey,
		).Scan(&newID)
		if errors.Is(e, pgx.ErrNoRows) {
			created = false
			return nil
		}
		if e != nil {
			return fmt.Errorf("store: insert insight: %w", e)
		}
		created = true
		return nil
	})
	return created, err
}

// --- Metric targets ------------------------------------------------------

const targetSelect = `
	SELECT t.id::text, t.metric_id::text, coalesce(m.metric_key,''), coalesce(m.display_name,''),
	       t.target_value, t.comparison, t.note, coalesce(u.name, u.email, ''),
	       t.created_at, t.updated_at
	FROM metric_targets t
	LEFT JOIN metrics m ON m.id = t.metric_id
	LEFT JOIN users u ON u.id = t.created_by`

func scanTarget(row pgx.Row) (MetricTarget, error) {
	var t MetricTarget
	err := row.Scan(&t.ID, &t.MetricID, &t.MetricKey, &t.MetricName, &t.TargetValue,
		&t.Comparison, &t.Note, &t.CreatedByName, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

// ListTargets returns the org's governed metric targets.
func (s *Store) ListTargets(ctx context.Context, orgID, actorUserID string) ([]MetricTarget, error) {
	var out []MetricTarget
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, targetSelect+` ORDER BY m.display_name`)
		if err != nil {
			return fmt.Errorf("store: list targets: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			t, err := scanTarget(rows)
			if err != nil {
				return fmt.Errorf("store: scan target: %w", err)
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	return out, err
}

// UpsertTargetInput sets (or replaces) a metric's governed target.
type UpsertTargetInput struct {
	OrgID         string
	ActorUserID   string
	MetricID      string
	TargetValue   float64
	Comparison    string
	Note          string
	CorrelationID string
}

// UpsertTarget writes the one governed target for a metric and audits it.
func (s *Store) UpsertTarget(ctx context.Context, in UpsertTargetInput) (MetricTarget, error) {
	if in.Comparison != "lte" {
		in.Comparison = "gte"
	}
	var t MetricTarget
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`INSERT INTO metric_targets
			   (id, organization_id, metric_id, target_value, comparison, note, created_by)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7::uuid)
			 ON CONFLICT (organization_id, metric_id) DO UPDATE
			   SET target_value = EXCLUDED.target_value, comparison = EXCLUDED.comparison,
			       note = EXCLUDED.note, updated_at = now()`,
			id.NewUUID(), in.OrgID, in.MetricID, in.TargetValue, in.Comparison, in.Note, in.ActorUserID)
		if err != nil {
			return fmt.Errorf("store: upsert target: %w", err)
		}
		if err := insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "metric_target.set",
			ResourceType: "metric", ResourceID: in.MetricID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"target": in.TargetValue, "comparison": in.Comparison},
		}); err != nil {
			return err
		}
		t, err = scanTarget(tx.QueryRow(ctx, targetSelect+` WHERE t.metric_id = $1::uuid`, in.MetricID))
		return err
	})
	if err != nil {
		return MetricTarget{}, err
	}
	return t, nil
}

// DeleteTarget removes a metric's governed target.
func (s *Store) DeleteTarget(ctx context.Context, orgID, actorUserID, metricID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM metric_targets WHERE metric_id = $1::uuid`, metricID)
		if err != nil {
			return fmt.Errorf("store: delete target: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "metric_target.removed",
			ResourceType: "metric", ResourceID: metricID, CorrelationID: correlationID,
		})
	})
}

// --- Scheduler support ---------------------------------------------------

// OrgsWithPublishedMetrics lists the distinct organizations that have at least one
// published metric, each paired with a member to act as (the metric's owner, who
// is a member of the org). Bypass-scoped, like the alert scheduler's DueAlerts
// (metrics admits a bypass-only SELECT policy, see 00008), so the background insight
// sweep can run across tenants and then write inside each org's scope.
func (s *Store) OrgsWithPublishedMetrics(ctx context.Context) ([]OrgActor, error) {
	var out []OrgActor
	err := s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT DISTINCT ON (organization_id) organization_id::text,
			        coalesce(owner_user_id::text, created_by::text, '')
			 FROM metrics
			 WHERE status = 'published'
			 ORDER BY organization_id, updated_at DESC`)
		if err != nil {
			return fmt.Errorf("store: orgs with metrics: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var o OrgActor
			if err := rows.Scan(&o.OrgID, &o.ActorUserID); err != nil {
				return fmt.Errorf("store: scan org actor: %w", err)
			}
			if o.ActorUserID != "" {
				out = append(out, o)
			}
		}
		return rows.Err()
	})
	return out, err
}

// AnomalyAlertsForMetric lists enabled anomaly-kind alerts watching a metric, so
// the insight engine can fire them when a qualifying signal is detected.
func (s *Store) AnomalyAlertsForMetric(ctx context.Context, orgID, actorUserID, metricID string) ([]Alert, error) {
	var out []Alert
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, alertSelect+
			` WHERE a.metric_id = $1::uuid AND a.enabled AND a.kind = 'anomaly'`, metricID)
		if err != nil {
			return fmt.Errorf("store: anomaly alerts: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			a, err := scanAlert(rows)
			if err != nil {
				return fmt.Errorf("store: scan alert: %w", err)
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}
