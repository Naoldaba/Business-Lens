package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/email"
	"github.com/business-lens/business-lens/internal/id"
)

// Phase 10: Reports Center (docs/implementation_plan.md Phase 10; spec §3.G).
//
// A report is a saved, governed definition; a report_run is one generated snapshot
// whose content is resolved in the Go plane and carries the figures, SQL, and
// evidence behind every section. Generation is idempotent on (report_id,
// period_key). The reports SELECT policy admits the background scheduler so due
// reports can be found across tenants and then generated inside each org's scope.

// --- Domain types -------------------------------------------------------

// Report is a saved report definition.
type Report struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	ReportType    string          `json:"report_type"` // executive|department|operational|custom
	Cadence       string          `json:"cadence"`     // manual|daily|weekly|monthly
	Sections      json.RawMessage `json:"sections"`
	Recipients    []string        `json:"recipients"`
	Enabled       bool            `json:"enabled"`
	LastRunAt     *time.Time      `json:"last_run_at,omitempty"`
	NextRunAt     *time.Time      `json:"next_run_at,omitempty"`
	CreatedByName string          `json:"created_by_name,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

// ReportRun is one generated snapshot of a report.
type ReportRun struct {
	ID          string          `json:"id"`
	ReportID    string          `json:"report_id"`
	ReportName  string          `json:"report_name,omitempty"`
	PeriodStart *time.Time      `json:"period_start,omitempty"`
	PeriodEnd   *time.Time      `json:"period_end,omitempty"`
	PeriodKey   string          `json:"period_key"`
	Title       string          `json:"title"`
	Content     json.RawMessage `json:"content,omitempty"`
	Status      string          `json:"status"`
	CreatedAt   time.Time       `json:"created_at"`
}

// DueReport is the minimal shape the cross-tenant scheduler needs.
type DueReport struct {
	ID          string
	OrgID       string
	ActorUserID string
	Cadence     string
}

// --- CRUD ----------------------------------------------------------------

// CreateReportInput creates a report definition.
type CreateReportInput struct {
	OrgID         string
	ActorUserID   string
	Name          string
	Description   string
	ReportType    string
	Cadence       string
	Sections      []byte
	Recipients    []string
	NextRunAt     *time.Time
	CorrelationID string
}

func (s *Store) CreateReport(ctx context.Context, in CreateReportInput) (Report, error) {
	reportID := id.NewUUID()
	if in.ReportType == "" {
		in.ReportType = "custom"
	}
	if in.Cadence == "" {
		in.Cadence = "manual"
	}
	if in.Recipients == nil {
		in.Recipients = []string{}
	}
	sections := in.Sections
	if len(sections) == 0 {
		sections = []byte("[]")
	}
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO reports
			   (id, organization_id, name, description, report_type, cadence, sections,
			    recipients, enabled, next_run_at, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7::jsonb, $8, true, $9, $10::uuid)`,
			reportID, in.OrgID, in.Name, in.Description, in.ReportType, in.Cadence,
			string(sections), in.Recipients, in.NextRunAt, in.ActorUserID); err != nil {
			return fmt.Errorf("store: create report: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "report.created",
			ResourceType: "report", ResourceID: reportID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"name": in.Name, "cadence": in.Cadence, "type": in.ReportType},
		})
	})
	if err != nil {
		return Report{}, err
	}
	return s.ReportByID(ctx, in.OrgID, in.ActorUserID, reportID)
}

// UpdateReportInput edits a report. Nil fields are left unchanged.
type UpdateReportInput struct {
	OrgID         string
	ActorUserID   string
	ReportID      string
	Name          *string
	Description   *string
	ReportType    *string
	Cadence       *string
	Sections      []byte
	Recipients    *[]string
	Enabled       *bool
	NextRunAt     *time.Time
	ClearNextRun  bool
	CorrelationID string
}

func (s *Store) UpdateReport(ctx context.Context, in UpdateReportInput) (Report, error) {
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		sets := []string{"updated_at = now()"}
		args := []any{in.ReportID}
		add := func(expr string, val any) {
			args = append(args, val)
			sets = append(sets, fmt.Sprintf("%s = $%d", expr, len(args)))
		}
		if in.Name != nil {
			add("name", *in.Name)
		}
		if in.Description != nil {
			add("description", *in.Description)
		}
		if in.ReportType != nil {
			add("report_type", *in.ReportType)
		}
		if in.Cadence != nil {
			add("cadence", *in.Cadence)
		}
		if in.Sections != nil {
			args = append(args, string(in.Sections))
			sets = append(sets, fmt.Sprintf("sections = $%d::jsonb", len(args)))
		}
		if in.Recipients != nil {
			add("recipients", *in.Recipients)
		}
		if in.Enabled != nil {
			add("enabled", *in.Enabled)
		}
		if in.ClearNextRun {
			sets = append(sets, "next_run_at = NULL")
		} else if in.NextRunAt != nil {
			add("next_run_at", *in.NextRunAt)
		}
		q := fmt.Sprintf(`UPDATE reports SET %s WHERE id = $1::uuid`, strings.Join(sets, ", "))
		tag, err := tx.Exec(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: update report: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "report.updated",
			ResourceType: "report", ResourceID: in.ReportID, CorrelationID: in.CorrelationID,
		})
	})
	if err != nil {
		return Report{}, err
	}
	return s.ReportByID(ctx, in.OrgID, in.ActorUserID, in.ReportID)
}

func (s *Store) DeleteReport(ctx context.Context, orgID, actorUserID, reportID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM reports WHERE id = $1::uuid`, reportID)
		if err != nil {
			return fmt.Errorf("store: delete report: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "report.deleted",
			ResourceType: "report", ResourceID: reportID, CorrelationID: correlationID,
		})
	})
}

const reportSelect = `
	SELECT r.id::text, r.name, r.description, r.report_type, r.cadence, r.sections,
	       r.recipients, r.enabled, r.last_run_at, r.next_run_at,
	       coalesce(u.name, u.email, ''), r.created_at, r.updated_at
	FROM reports r
	LEFT JOIN users u ON u.id = r.created_by`

func scanReport(row pgx.Row) (Report, error) {
	var r Report
	err := row.Scan(&r.ID, &r.Name, &r.Description, &r.ReportType, &r.Cadence, &r.Sections,
		&r.Recipients, &r.Enabled, &r.LastRunAt, &r.NextRunAt,
		&r.CreatedByName, &r.CreatedAt, &r.UpdatedAt)
	return r, err
}

func (s *Store) ListReports(ctx context.Context, orgID, actorUserID string) ([]Report, error) {
	var out []Report
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, reportSelect+` ORDER BY r.updated_at DESC`)
		if err != nil {
			return fmt.Errorf("store: list reports: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			r, err := scanReport(rows)
			if err != nil {
				return fmt.Errorf("store: scan report: %w", err)
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) ReportByID(ctx context.Context, orgID, actorUserID, reportID string) (Report, error) {
	var r Report
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		r, err = scanReport(tx.QueryRow(ctx, reportSelect+` WHERE r.id = $1::uuid`, reportID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return Report{}, err
	}
	return r, nil
}

// --- Runs ----------------------------------------------------------------

// RecordReportRunInput is one generated report snapshot.
type RecordReportRunInput struct {
	OrgID       string
	ActorUserID string
	ReportID    string
	PeriodStart *time.Time
	PeriodEnd   *time.Time
	PeriodKey   string
	Title       string
	Content     []byte
	NextRunAt   *time.Time
	// Delivery (Phase 16): when a NEW run is created, one report_ready email is
	// enqueued per recipient, atomically in this run's transaction. Link is the
	// public URL recipients open to read the run. Empty Recipients delivers nothing.
	Recipients []string
	Link       string
	OrgName    string
}

// RecordReportRun stores a run idempotently (one per report per period), advances
// the report's bookkeeping, and audits it. It returns the stored run and whether a
// NEW run was created.
func (s *Store) RecordReportRun(ctx context.Context, in RecordReportRunInput) (ReportRun, bool, error) {
	content := in.Content
	if len(content) == 0 {
		content = []byte("{}")
	}
	var run ReportRun
	created := false
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`UPDATE reports SET last_run_at = now(), next_run_at = $2, updated_at = now()
			 WHERE id = $1::uuid`, in.ReportID, in.NextRunAt); err != nil {
			return fmt.Errorf("store: advance report: %w", err)
		}
		err := tx.QueryRow(ctx,
			`INSERT INTO report_runs
			   (id, organization_id, report_id, period_start, period_end, period_key,
			    title, content, status, created_by)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8::jsonb, 'generated', $9::uuid)
			 ON CONFLICT (report_id, period_key) DO NOTHING
			 RETURNING id::text, report_id::text, period_start, period_end, period_key,
			           title, status, created_at`,
			id.NewUUID(), in.OrgID, in.ReportID, in.PeriodStart, in.PeriodEnd, in.PeriodKey,
			in.Title, string(content), in.ActorUserID,
		).Scan(&run.ID, &run.ReportID, &run.PeriodStart, &run.PeriodEnd, &run.PeriodKey,
			&run.Title, &run.Status, &run.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			// A run for this period already exists: idempotent no-op.
			created = false
			return nil
		}
		if err != nil {
			return fmt.Errorf("store: insert report run: %w", err)
		}
		created = true
		run.Content = content
		// Deliver (Phase 16): enqueue one report_ready email per recipient in this
		// same transaction, so delivery commits with the run and the idempotency
		// key above makes it exactly-once (a retried tick that no-ops the run sends
		// nothing).
		for _, to := range in.Recipients {
			if err := enqueueEmail(ctx, tx, in.OrgID, email.TemplateReportReady, to, email.Payload{
				Title: in.Title, Link: in.Link, OrgName: in.OrgName,
			}); err != nil {
				return err
			}
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "report.generated",
			ResourceType: "report", ResourceID: in.ReportID,
			Metadata: map[string]any{"period": in.PeriodKey, "delivered": len(in.Recipients)},
		})
	})
	if err != nil {
		return ReportRun{}, false, err
	}
	return run, created, nil
}

// ListReportRuns returns recent runs, optionally filtered to one report.
func (s *Store) ListReportRuns(ctx context.Context, orgID, actorUserID, reportID string, limit int) ([]ReportRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []ReportRun
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		q := `SELECT rr.id::text, rr.report_id::text, coalesce(r.name,''), rr.period_start,
		             rr.period_end, rr.period_key, rr.title, rr.status, rr.created_at
		      FROM report_runs rr
		      LEFT JOIN reports r ON r.id = rr.report_id`
		args := []any{limit}
		if reportID != "" {
			q += ` WHERE rr.report_id = $2::uuid`
			args = append(args, reportID)
		}
		q += ` ORDER BY rr.created_at DESC LIMIT $1`
		rows, err := tx.Query(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: list report runs: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var rr ReportRun
			if err := rows.Scan(&rr.ID, &rr.ReportID, &rr.ReportName, &rr.PeriodStart,
				&rr.PeriodEnd, &rr.PeriodKey, &rr.Title, &rr.Status, &rr.CreatedAt); err != nil {
				return fmt.Errorf("store: scan report run: %w", err)
			}
			out = append(out, rr)
		}
		return rows.Err()
	})
	return out, err
}

// ReportRunByID returns a run with its full content body.
func (s *Store) ReportRunByID(ctx context.Context, orgID, actorUserID, runID string) (ReportRun, error) {
	var rr ReportRun
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`SELECT rr.id::text, rr.report_id::text, coalesce(r.name,''), rr.period_start,
			        rr.period_end, rr.period_key, rr.title, rr.content, rr.status, rr.created_at
			 FROM report_runs rr
			 LEFT JOIN reports r ON r.id = rr.report_id
			 WHERE rr.id = $1::uuid`, runID).
			Scan(&rr.ID, &rr.ReportID, &rr.ReportName, &rr.PeriodStart, &rr.PeriodEnd,
				&rr.PeriodKey, &rr.Title, &rr.Content, &rr.Status, &rr.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return ReportRun{}, err
	}
	return rr, nil
}

// --- Scheduler support ---------------------------------------------------

// DueReports reads enabled, scheduled reports whose next run is due, across all
// tenants (bypass-scoped), each paired with its creator to act as.
func (s *Store) DueReports(ctx context.Context, limit int) ([]DueReport, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var out []DueReport
	err := s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT id::text, organization_id::text, coalesce(created_by::text,''), cadence
			 FROM reports
			 WHERE enabled AND cadence <> 'manual'
			   AND next_run_at IS NOT NULL AND next_run_at <= now()
			 ORDER BY next_run_at
			 LIMIT $1`, limit)
		if err != nil {
			return fmt.Errorf("store: due reports: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var d DueReport
			if err := rows.Scan(&d.ID, &d.OrgID, &d.ActorUserID, &d.Cadence); err != nil {
				return fmt.Errorf("store: scan due report: %w", err)
			}
			if d.ActorUserID != "" {
				out = append(out, d)
			}
		}
		return rows.Err()
	})
	return out, err
}
