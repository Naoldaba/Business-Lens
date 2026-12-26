package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/email"
	"github.com/business-lens/business-lens/internal/id"
)

// Phase 8: scheduled KPI alerts (docs/implementation_plan.md Phase 8; spec §3.E
// subset, §7.8).
//
// An alert subscribes a governed metric to a threshold on a cadence. The
// scheduler resolves the metric through the semantic layer and records one event
// per evaluation period; the (alert_id, period_key) unique constraint makes that
// idempotent (spec §7.8 acceptance).

// --- Domain types -------------------------------------------------------

// Alert is a KPI threshold subscription.
type Alert struct {
	ID              string     `json:"id"`
	MetricID        string     `json:"metric_id"`
	MetricKey       string     `json:"metric_key,omitempty"`
	MetricName      string     `json:"metric_name,omitempty"`
	Name            string     `json:"name"`
	// Kind: 'threshold' (metric <op> threshold on a cadence, Phase 8) or 'anomaly'
	// (fired by the Phase 9 insight engine when a signal of at least MinSeverity is
	// detected for the metric).
	Kind            string     `json:"kind"`
	MinSeverity     string     `json:"min_severity"` // info|warning|critical (anomaly kind)
	Comparison      string     `json:"comparison"`   // gt|gte|lt|lte|eq|neq
	Threshold       float64    `json:"threshold"`
	Cadence         string     `json:"cadence"` // hourly|daily|weekly
	Recipients      []string   `json:"recipients"`
	Enabled         bool       `json:"enabled"`
	LastValue       *float64   `json:"last_value,omitempty"`
	LastEvaluatedAt *time.Time `json:"last_evaluated_at,omitempty"`
	NextRunAt       *time.Time `json:"next_run_at,omitempty"`
	CreatedByName   string     `json:"created_by_name,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// AlertEvent is one recorded evaluation outcome (a breach, or a first clear).
type AlertEvent struct {
	ID           string    `json:"id"`
	AlertID      string    `json:"alert_id"`
	AlertName    string    `json:"alert_name,omitempty"`
	MetricKey    string    `json:"metric_key,omitempty"`
	PeriodKey    string    `json:"period_key"`
	Status       string    `json:"status"` // breach|ok
	Value        *float64  `json:"value,omitempty"`
	Threshold    float64   `json:"threshold"`
	Comparison   string    `json:"comparison"`
	Message      string    `json:"message"`
	Acknowledged bool      `json:"acknowledged"`
	CreatedAt    time.Time `json:"created_at"`
}

// DueAlert is the minimal shape the cross-tenant scheduler needs to evaluate an
// alert: who owns it (org + actor for tenant scope) and its condition.
type DueAlert struct {
	ID          string
	OrgID       string
	ActorUserID string // the alert's creator, used as the RLS actor for evaluation
	MetricID    string
	Name        string
	Comparison  string
	Threshold   float64
	Cadence     string
	Recipients  []string
}

// OrgActor pairs an organization with a member to act as for background work.
type OrgActor struct {
	OrgID       string
	ActorUserID string
}

// --- CRUD ----------------------------------------------------------------

// CreateAlertInput creates a KPI threshold subscription.
type CreateAlertInput struct {
	OrgID         string
	ActorUserID   string
	MetricID      string
	Name          string
	Kind          string
	MinSeverity   string
	Comparison    string
	Threshold     float64
	Cadence       string
	Recipients    []string
	CorrelationID string
}

func (s *Store) CreateAlert(ctx context.Context, in CreateAlertInput) (Alert, error) {
	alertID := id.NewUUID()
	if in.Cadence == "" {
		in.Cadence = "daily"
	}
	if in.Kind != "anomaly" {
		in.Kind = "threshold"
	}
	if in.MinSeverity == "" {
		in.MinSeverity = "warning"
	}
	// comparison/threshold are unused for an anomaly alert but the column has a
	// CHECK constraint; default it so a direct store call is always valid.
	if in.Comparison == "" {
		in.Comparison = "gt"
	}
	if in.Recipients == nil {
		in.Recipients = []string{}
	}
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO alerts
			   (id, organization_id, metric_id, name, kind, min_severity, comparison,
			    threshold, cadence, recipients, enabled, next_run_at, created_by)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9, $10, true, now(), $11::uuid)`,
			alertID, in.OrgID, in.MetricID, in.Name, in.Kind, in.MinSeverity, in.Comparison,
			in.Threshold, in.Cadence, in.Recipients, in.ActorUserID); err != nil {
			return fmt.Errorf("store: create alert: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "alert.created",
			ResourceType: "alert", ResourceID: alertID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"metric_id": in.MetricID, "kind": in.Kind, "comparison": in.Comparison, "threshold": in.Threshold},
		})
	})
	if err != nil {
		return Alert{}, err
	}
	return s.AlertByID(ctx, in.OrgID, in.ActorUserID, alertID)
}

// UpdateAlertInput edits a subscription. Nil fields are left unchanged.
type UpdateAlertInput struct {
	OrgID         string
	ActorUserID   string
	AlertID       string
	Name          *string
	MinSeverity   *string
	Comparison    *string
	Threshold     *float64
	Cadence       *string
	Recipients    *[]string
	Enabled       *bool
	CorrelationID string
}

func (s *Store) UpdateAlert(ctx context.Context, in UpdateAlertInput) (Alert, error) {
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		sets := []string{"updated_at = now()"}
		args := []any{in.AlertID}
		add := func(expr string, val any) {
			args = append(args, val)
			sets = append(sets, fmt.Sprintf("%s = $%d", expr, len(args)))
		}
		if in.Name != nil {
			add("name", *in.Name)
		}
		if in.MinSeverity != nil {
			add("min_severity", *in.MinSeverity)
		}
		if in.Comparison != nil {
			add("comparison", *in.Comparison)
		}
		if in.Threshold != nil {
			add("threshold", *in.Threshold)
		}
		if in.Cadence != nil {
			add("cadence", *in.Cadence)
		}
		if in.Recipients != nil {
			add("recipients", *in.Recipients)
		}
		if in.Enabled != nil {
			add("enabled", *in.Enabled)
			// Re-enabling makes the alert due now.
			if *in.Enabled {
				sets = append(sets, "next_run_at = now()")
			}
		}
		q := fmt.Sprintf(`UPDATE alerts SET %s WHERE id = $1::uuid`, strings.Join(sets, ", "))
		tag, err := tx.Exec(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: update alert: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "alert.updated",
			ResourceType: "alert", ResourceID: in.AlertID, CorrelationID: in.CorrelationID,
		})
	})
	if err != nil {
		return Alert{}, err
	}
	return s.AlertByID(ctx, in.OrgID, in.ActorUserID, in.AlertID)
}

func (s *Store) DeleteAlert(ctx context.Context, orgID, actorUserID, alertID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM alerts WHERE id = $1::uuid`, alertID)
		if err != nil {
			return fmt.Errorf("store: delete alert: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "alert.deleted",
			ResourceType: "alert", ResourceID: alertID, CorrelationID: correlationID,
		})
	})
}

const alertSelect = `
	SELECT a.id::text, a.metric_id::text, coalesce(m.metric_key,''), coalesce(m.display_name,''),
	       a.name, a.kind, a.min_severity, a.comparison, a.threshold, a.cadence, a.recipients, a.enabled,
	       a.last_value, a.last_evaluated_at, a.next_run_at,
	       coalesce(u.name, u.email, ''), a.created_at, a.updated_at
	FROM alerts a
	LEFT JOIN metrics m ON m.id = a.metric_id
	LEFT JOIN users u ON u.id = a.created_by`

func scanAlert(row pgx.Row) (Alert, error) {
	var a Alert
	err := row.Scan(&a.ID, &a.MetricID, &a.MetricKey, &a.MetricName,
		&a.Name, &a.Kind, &a.MinSeverity, &a.Comparison, &a.Threshold, &a.Cadence, &a.Recipients, &a.Enabled,
		&a.LastValue, &a.LastEvaluatedAt, &a.NextRunAt,
		&a.CreatedByName, &a.CreatedAt, &a.UpdatedAt)
	return a, err
}

func (s *Store) ListAlerts(ctx context.Context, orgID, actorUserID string) ([]Alert, error) {
	var out []Alert
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, alertSelect+` ORDER BY a.created_at DESC`)
		if err != nil {
			return fmt.Errorf("store: list alerts: %w", err)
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

func (s *Store) AlertByID(ctx context.Context, orgID, actorUserID, alertID string) (Alert, error) {
	var a Alert
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		a, err = scanAlert(tx.QueryRow(ctx, alertSelect+` WHERE a.id = $1::uuid`, alertID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return Alert{}, err
	}
	return a, nil
}

// --- Inbox (events) ------------------------------------------------------

func (s *Store) ListAlertEvents(ctx context.Context, orgID, actorUserID string, limit int) ([]AlertEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	var out []AlertEvent
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT e.id::text, e.alert_id::text, coalesce(a.name,''), coalesce(m.metric_key,''),
			        e.period_key, e.status, e.value, e.threshold, e.comparison, e.message,
			        e.acknowledged, e.created_at
			 FROM alert_events e
			 LEFT JOIN alerts a ON a.id = e.alert_id
			 LEFT JOIN metrics m ON m.id = a.metric_id
			 ORDER BY e.created_at DESC
			 LIMIT $1`, limit)
		if err != nil {
			return fmt.Errorf("store: list alert events: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var e AlertEvent
			if err := rows.Scan(&e.ID, &e.AlertID, &e.AlertName, &e.MetricKey,
				&e.PeriodKey, &e.Status, &e.Value, &e.Threshold, &e.Comparison, &e.Message,
				&e.Acknowledged, &e.CreatedAt); err != nil {
				return fmt.Errorf("store: scan alert event: %w", err)
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}

// UnacknowledgedCount is the alerts-inbox badge: open (unacknowledged) breaches.
func (s *Store) UnacknowledgedCount(ctx context.Context, orgID, actorUserID string) (int, error) {
	var n int
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT count(*) FROM alert_events
			 WHERE status = 'breach' AND NOT acknowledged`).Scan(&n)
	})
	return n, err
}

func (s *Store) AcknowledgeEvent(ctx context.Context, orgID, actorUserID, eventID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE alert_events SET acknowledged = true WHERE id = $1::uuid`, eventID)
		if err != nil {
			return fmt.Errorf("store: acknowledge event: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "alert.acknowledged",
			ResourceType: "alert_event", ResourceID: eventID, CorrelationID: correlationID,
		})
	})
}

// --- Scheduler support ---------------------------------------------------

// DueAlerts reads enabled alerts whose next run is due, across all tenants. It
// runs with the narrowly-scoped bypass that the alerts RLS policy admits (see
// 00007); each alert is then evaluated inside its own organization's scope.
func (s *Store) DueAlerts(ctx context.Context, limit int) ([]DueAlert, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var out []DueAlert
	err := s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT id::text, organization_id::text, coalesce(created_by::text,''),
			        metric_id::text, name, comparison, threshold, cadence, recipients
			 FROM alerts
			 WHERE enabled AND kind = 'threshold' AND (next_run_at IS NULL OR next_run_at <= now())
			 ORDER BY next_run_at NULLS FIRST
			 LIMIT $1`, limit)
		if err != nil {
			return fmt.Errorf("store: due alerts: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var d DueAlert
			if err := rows.Scan(&d.ID, &d.OrgID, &d.ActorUserID, &d.MetricID,
				&d.Name, &d.Comparison, &d.Threshold, &d.Cadence, &d.Recipients); err != nil {
				return fmt.Errorf("store: scan due alert: %w", err)
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

// SchedulableOrgs lists the distinct organizations (with a member to act as) that
// have alert subscriptions, so the scheduler can also generate their weekly
// summaries. Bypass-scoped, like DueAlerts.
func (s *Store) SchedulableOrgs(ctx context.Context) ([]OrgActor, error) {
	var out []OrgActor
	err := s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT DISTINCT ON (organization_id) organization_id::text, coalesce(created_by::text,'')
			 FROM alerts
			 WHERE created_by IS NOT NULL
			 ORDER BY organization_id, created_at DESC`)
		if err != nil {
			return fmt.Errorf("store: schedulable orgs: %w", err)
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

// RecordEvaluationInput is the outcome of evaluating one alert.
type RecordEvaluationInput struct {
	OrgID       string
	ActorUserID string
	AlertID     string
	AlertName   string
	PeriodKey   string
	Status      string // breach | ok
	Value       *float64
	Threshold   float64
	Comparison  string
	Message     string
	NextRunAt   time.Time
	// Delivery (Phase 17): when a NEW breach event is created, one alert_fired
	// email is enqueued per recipient, atomically in this event's transaction.
	// Link is the public URL recipients open. Empty Recipients delivers nothing.
	Recipients []string
	Link       string
	OrgName    string
}

// RecordEvaluation records an evaluation idempotently and advances the alert's
// bookkeeping. An event row is inserted only when none exists for this
// (alert, period) — the idempotency guarantee (spec §7.8). It returns whether a
// NEW event was created (so the caller notifies exactly once), inside the alert's
// own tenant scope.
func (s *Store) RecordEvaluation(ctx context.Context, in RecordEvaluationInput) (created bool, err error) {
	err = s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		// Always advance the alert's bookkeeping so it is not re-evaluated in a tight
		// loop even when no new event is written.
		if _, e := tx.Exec(ctx,
			`UPDATE alerts SET last_value = $2, last_evaluated_at = now(), next_run_at = $3, updated_at = now()
			 WHERE id = $1::uuid`,
			in.AlertID, in.Value, in.NextRunAt); e != nil {
			return fmt.Errorf("store: update alert bookkeeping: %w", e)
		}
		var newID string
		e := tx.QueryRow(ctx,
			`INSERT INTO alert_events
			   (id, organization_id, alert_id, period_key, status, value, threshold, comparison, message)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9)
			 ON CONFLICT (alert_id, period_key) DO NOTHING
			 RETURNING id::text`,
			id.NewUUID(), in.OrgID, in.AlertID, in.PeriodKey, in.Status,
			in.Value, in.Threshold, in.Comparison, in.Message).Scan(&newID)
		if errors.Is(e, pgx.ErrNoRows) {
			// An event for this period already exists: idempotent no-op.
			created = false
			return nil
		}
		if e != nil {
			return fmt.Errorf("store: insert alert event: %w", e)
		}
		created = true
		// Deliver (Phase 17): enqueue one alert_fired email per recipient in this
		// same transaction (only for a breach), so delivery commits with the event
		// and the idempotency key above makes it exactly-once.
		if in.Status == "breach" {
			for _, to := range in.Recipients {
				if err := enqueueEmail(ctx, tx, in.OrgID, email.TemplateAlertFired, to, email.Payload{
					Title: in.AlertName, Body: in.Message, Link: in.Link, OrgName: in.OrgName,
				}); err != nil {
					return err
				}
			}
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "alert.evaluated",
			ResourceType: "alert", ResourceID: in.AlertID,
			Metadata: map[string]any{"status": in.Status, "period": in.PeriodKey, "delivered": len(in.Recipients)},
		})
	})
	return created, err
}

// AdvanceAlert records a completed non-breach evaluation: it updates the alert's
// last value and schedules the next run, writing no event (a metric simply within
// its threshold is not a notable, audited occurrence).
func (s *Store) AdvanceAlert(ctx context.Context, orgID, actorUserID, alertID string, value *float64, nextRunAt time.Time) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`UPDATE alerts SET last_value = $2, last_evaluated_at = now(), next_run_at = $3, updated_at = now()
			 WHERE id = $1::uuid`, alertID, value, nextRunAt); err != nil {
			return fmt.Errorf("store: advance alert: %w", err)
		}
		return nil
	})
}

// DeferAlert advances an alert's next run without writing an event — used when an
// evaluation could not be completed (e.g. the metric failed to resolve), so the
// scheduler does not retry it in a tight loop. The reason is audited.
func (s *Store) DeferAlert(ctx context.Context, orgID, actorUserID, alertID string, nextRunAt time.Time, reason string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`UPDATE alerts SET last_evaluated_at = now(), next_run_at = $2, updated_at = now()
			 WHERE id = $1::uuid`, alertID, nextRunAt); err != nil {
			return fmt.Errorf("store: defer alert: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "alert.eval_error",
			ResourceType: "alert", ResourceID: alertID,
			Metadata: map[string]any{"reason": reason},
		})
	})
}
