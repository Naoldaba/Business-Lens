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

// Phase 11: Forecasting & what-if analysis (docs/implementation_plan.md Phase 11;
// spec §3.F, §10).
//
// A forecast is a saved, governed definition — a time-aware metric projected a
// horizon ahead at a confidence level, optionally with a what-if adjustment. A
// forecast_run is one stored snapshot whose content carries the predicted points
// (with their confidence band and scenarios), so later actuals can be compared for
// forecast-vs-actual accuracy. A projection is always an estimate, never a fact.
//
// Snapshots are idempotent on (forecast_id, period_key). The forecasts SELECT/
// UPDATE policies admit the background scheduler so due forecasts can be found
// across tenants and refreshed inside each org's scope.

// --- Domain types -------------------------------------------------------

// Forecast is a saved forecast definition.
type Forecast struct {
	ID            string     `json:"id"`
	MetricID      string     `json:"metric_id"`
	MetricKey     string     `json:"metric_key,omitempty"`
	MetricName    string     `json:"metric_name,omitempty"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	Grain         string     `json:"grain"`
	Horizon       int        `json:"horizon"`
	Confidence    float64    `json:"confidence"`
	AdjustmentPct float64    `json:"adjustment_pct"`
	Cadence       string     `json:"cadence"`
	Enabled       bool       `json:"enabled"`
	LastRunAt     *time.Time `json:"last_run_at,omitempty"`
	NextRunAt     *time.Time `json:"next_run_at,omitempty"`
	CreatedByName string     `json:"created_by_name,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// ForecastRun is one stored projection snapshot.
type ForecastRun struct {
	ID           string          `json:"id"`
	ForecastID   string          `json:"forecast_id"`
	ForecastName string          `json:"forecast_name,omitempty"`
	MetricID     string          `json:"metric_id,omitempty"`
	Grain        string          `json:"grain"`
	Horizon      int             `json:"horizon"`
	Method       string          `json:"method"`
	BacktestMAPE float64         `json:"backtest_mape"`
	Content      json.RawMessage `json:"content,omitempty"`
	PeriodKey    string          `json:"period_key"`
	CreatedAt    time.Time       `json:"created_at"`
}

// DueForecast is the minimal shape the cross-tenant scheduler needs.
type DueForecast struct {
	ID          string
	OrgID       string
	ActorUserID string
	Cadence     string
}

// --- CRUD ----------------------------------------------------------------

// CreateForecastInput creates a forecast definition.
type CreateForecastInput struct {
	OrgID         string
	ActorUserID   string
	MetricID      string
	Name          string
	Description   string
	Grain         string
	Horizon       int
	Confidence    float64
	AdjustmentPct float64
	Cadence       string
	NextRunAt     *time.Time
	CorrelationID string
}

func (s *Store) CreateForecast(ctx context.Context, in CreateForecastInput) (Forecast, error) {
	forecastID := id.NewUUID()
	if in.Grain == "" {
		in.Grain = "month"
	}
	if in.Horizon <= 0 {
		in.Horizon = 6
	}
	if !(in.Confidence > 0 && in.Confidence < 1) {
		in.Confidence = 0.80
	}
	if in.Cadence == "" {
		in.Cadence = "manual"
	}
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO forecasts
			   (id, organization_id, metric_id, name, description, grain, horizon,
			    confidence, adjustment_pct, cadence, enabled, next_run_at, created_by)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9, $10, true, $11, $12::uuid)`,
			forecastID, in.OrgID, in.MetricID, in.Name, in.Description, in.Grain, in.Horizon,
			in.Confidence, in.AdjustmentPct, in.Cadence, in.NextRunAt, in.ActorUserID); err != nil {
			return fmt.Errorf("store: create forecast: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "forecast.created",
			ResourceType: "forecast", ResourceID: forecastID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"name": in.Name, "metric_id": in.MetricID, "horizon": in.Horizon},
		})
	})
	if err != nil {
		return Forecast{}, err
	}
	return s.ForecastByID(ctx, in.OrgID, in.ActorUserID, forecastID)
}

// UpdateForecastInput edits a forecast. Nil fields are left unchanged.
type UpdateForecastInput struct {
	OrgID         string
	ActorUserID   string
	ForecastID    string
	Name          *string
	Description   *string
	Grain         *string
	Horizon       *int
	Confidence    *float64
	AdjustmentPct *float64
	Cadence       *string
	Enabled       *bool
	NextRunAt     *time.Time
	ClearNextRun  bool
	CorrelationID string
}

func (s *Store) UpdateForecast(ctx context.Context, in UpdateForecastInput) (Forecast, error) {
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		sets := []string{"updated_at = now()"}
		args := []any{in.ForecastID}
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
		if in.Grain != nil {
			add("grain", *in.Grain)
		}
		if in.Horizon != nil {
			add("horizon", *in.Horizon)
		}
		if in.Confidence != nil {
			add("confidence", *in.Confidence)
		}
		if in.AdjustmentPct != nil {
			add("adjustment_pct", *in.AdjustmentPct)
		}
		if in.Cadence != nil {
			add("cadence", *in.Cadence)
		}
		if in.Enabled != nil {
			add("enabled", *in.Enabled)
		}
		if in.ClearNextRun {
			sets = append(sets, "next_run_at = NULL")
		} else if in.NextRunAt != nil {
			add("next_run_at", *in.NextRunAt)
		}
		q := fmt.Sprintf(`UPDATE forecasts SET %s WHERE id = $1::uuid`, strings.Join(sets, ", "))
		tag, err := tx.Exec(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: update forecast: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "forecast.updated",
			ResourceType: "forecast", ResourceID: in.ForecastID, CorrelationID: in.CorrelationID,
		})
	})
	if err != nil {
		return Forecast{}, err
	}
	return s.ForecastByID(ctx, in.OrgID, in.ActorUserID, in.ForecastID)
}

func (s *Store) DeleteForecast(ctx context.Context, orgID, actorUserID, forecastID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM forecasts WHERE id = $1::uuid`, forecastID)
		if err != nil {
			return fmt.Errorf("store: delete forecast: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "forecast.deleted",
			ResourceType: "forecast", ResourceID: forecastID, CorrelationID: correlationID,
		})
	})
}

const forecastSelect = `
	SELECT f.id::text, f.metric_id::text, coalesce(m.metric_key,''), coalesce(m.display_name,''),
	       f.name, f.description, f.grain, f.horizon, f.confidence, f.adjustment_pct,
	       f.cadence, f.enabled, f.last_run_at, f.next_run_at,
	       coalesce(u.name, u.email, ''), f.created_at, f.updated_at
	FROM forecasts f
	LEFT JOIN metrics m ON m.id = f.metric_id
	LEFT JOIN users u ON u.id = f.created_by`

func scanForecast(row pgx.Row) (Forecast, error) {
	var f Forecast
	err := row.Scan(&f.ID, &f.MetricID, &f.MetricKey, &f.MetricName, &f.Name, &f.Description,
		&f.Grain, &f.Horizon, &f.Confidence, &f.AdjustmentPct, &f.Cadence, &f.Enabled,
		&f.LastRunAt, &f.NextRunAt, &f.CreatedByName, &f.CreatedAt, &f.UpdatedAt)
	return f, err
}

func (s *Store) ListForecasts(ctx context.Context, orgID, actorUserID string) ([]Forecast, error) {
	var out []Forecast
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, forecastSelect+` ORDER BY f.updated_at DESC`)
		if err != nil {
			return fmt.Errorf("store: list forecasts: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			f, err := scanForecast(rows)
			if err != nil {
				return fmt.Errorf("store: scan forecast: %w", err)
			}
			out = append(out, f)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) ForecastByID(ctx context.Context, orgID, actorUserID, forecastID string) (Forecast, error) {
	var f Forecast
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		f, err = scanForecast(tx.QueryRow(ctx, forecastSelect+` WHERE f.id = $1::uuid`, forecastID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return Forecast{}, err
	}
	return f, nil
}

// --- Runs ----------------------------------------------------------------

// RecordForecastRunInput is one generated forecast snapshot.
type RecordForecastRunInput struct {
	OrgID        string
	ActorUserID  string
	ForecastID   string
	MetricID     string
	Grain        string
	Horizon      int
	Method       string
	BacktestMAPE float64
	Content      []byte
	PeriodKey    string
	NextRunAt    *time.Time
}

// RecordForecastRun stores a snapshot idempotently (one per forecast per period),
// advances the forecast's bookkeeping, and audits it. It returns the stored run and
// whether a NEW run was created.
func (s *Store) RecordForecastRun(ctx context.Context, in RecordForecastRunInput) (ForecastRun, bool, error) {
	content := in.Content
	if len(content) == 0 {
		content = []byte("{}")
	}
	var run ForecastRun
	created := false
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`UPDATE forecasts SET last_run_at = now(), next_run_at = $2, updated_at = now()
			 WHERE id = $1::uuid`, in.ForecastID, in.NextRunAt); err != nil {
			return fmt.Errorf("store: advance forecast: %w", err)
		}
		err := tx.QueryRow(ctx,
			`INSERT INTO forecast_runs
			   (id, organization_id, forecast_id, metric_id, grain, horizon, method,
			    backtest_mape, content, period_key, created_by)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9::jsonb, $10, $11::uuid)
			 ON CONFLICT (forecast_id, period_key) DO NOTHING
			 RETURNING id::text, forecast_id::text, grain, horizon, method, backtest_mape,
			           period_key, created_at`,
			id.NewUUID(), in.OrgID, in.ForecastID, nullableUUID(in.MetricID), in.Grain,
			in.Horizon, in.Method, in.BacktestMAPE, string(content), in.PeriodKey, in.ActorUserID,
		).Scan(&run.ID, &run.ForecastID, &run.Grain, &run.Horizon, &run.Method,
			&run.BacktestMAPE, &run.PeriodKey, &run.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			created = false
			return nil
		}
		if err != nil {
			return fmt.Errorf("store: insert forecast run: %w", err)
		}
		created = true
		run.Content = content
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "forecast.generated",
			ResourceType: "forecast", ResourceID: in.ForecastID,
			Metadata: map[string]any{"period": in.PeriodKey, "method": in.Method},
		})
	})
	if err != nil {
		return ForecastRun{}, false, err
	}
	return run, created, nil
}

// ListForecastRuns returns recent snapshots for one forecast, newest first.
func (s *Store) ListForecastRuns(ctx context.Context, orgID, actorUserID, forecastID string, limit int) ([]ForecastRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []ForecastRun
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT fr.id::text, fr.forecast_id::text, coalesce(f.name,''), fr.grain, fr.horizon,
			        fr.method, fr.backtest_mape, fr.period_key, fr.created_at
			 FROM forecast_runs fr
			 LEFT JOIN forecasts f ON f.id = fr.forecast_id
			 WHERE fr.forecast_id = $2::uuid
			 ORDER BY fr.created_at DESC LIMIT $1`, limit, forecastID)
		if err != nil {
			return fmt.Errorf("store: list forecast runs: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var fr ForecastRun
			if err := rows.Scan(&fr.ID, &fr.ForecastID, &fr.ForecastName, &fr.Grain, &fr.Horizon,
				&fr.Method, &fr.BacktestMAPE, &fr.PeriodKey, &fr.CreatedAt); err != nil {
				return fmt.Errorf("store: scan forecast run: %w", err)
			}
			out = append(out, fr)
		}
		return rows.Err()
	})
	return out, err
}

// ForecastRunByID returns one snapshot with its full content body.
func (s *Store) ForecastRunByID(ctx context.Context, orgID, actorUserID, runID string) (ForecastRun, error) {
	var fr ForecastRun
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`SELECT fr.id::text, fr.forecast_id::text, coalesce(f.name,''), coalesce(fr.metric_id::text,''),
			        fr.grain, fr.horizon, fr.method, fr.backtest_mape, fr.content, fr.period_key, fr.created_at
			 FROM forecast_runs fr
			 LEFT JOIN forecasts f ON f.id = fr.forecast_id
			 WHERE fr.id = $1::uuid`, runID).
			Scan(&fr.ID, &fr.ForecastID, &fr.ForecastName, &fr.MetricID, &fr.Grain, &fr.Horizon,
				&fr.Method, &fr.BacktestMAPE, &fr.Content, &fr.PeriodKey, &fr.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return ForecastRun{}, err
	}
	return fr, nil
}

// LatestForecastRun returns the most recent snapshot for a forecast, or ErrNotFound
// when none has been generated yet.
func (s *Store) LatestForecastRun(ctx context.Context, orgID, actorUserID, forecastID string) (ForecastRun, error) {
	var fr ForecastRun
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`SELECT fr.id::text, fr.forecast_id::text, coalesce(fr.metric_id::text,''), fr.grain,
			        fr.horizon, fr.method, fr.backtest_mape, fr.content, fr.period_key, fr.created_at
			 FROM forecast_runs fr
			 WHERE fr.forecast_id = $1::uuid
			 ORDER BY fr.created_at DESC LIMIT 1`, forecastID).
			Scan(&fr.ID, &fr.ForecastID, &fr.MetricID, &fr.Grain, &fr.Horizon, &fr.Method,
				&fr.BacktestMAPE, &fr.Content, &fr.PeriodKey, &fr.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return ForecastRun{}, err
	}
	return fr, nil
}

// --- Scheduler support ---------------------------------------------------

// DueForecasts reads enabled, scheduled forecasts whose next run is due, across all
// tenants (bypass-scoped), each paired with its creator to act as.
func (s *Store) DueForecasts(ctx context.Context, limit int) ([]DueForecast, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var out []DueForecast
	err := s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT id::text, organization_id::text, coalesce(created_by::text,''), cadence
			 FROM forecasts
			 WHERE enabled AND cadence <> 'manual'
			   AND next_run_at IS NOT NULL AND next_run_at <= now()
			 ORDER BY next_run_at
			 LIMIT $1`, limit)
		if err != nil {
			return fmt.Errorf("store: due forecasts: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var d DueForecast
			if err := rows.Scan(&d.ID, &d.OrgID, &d.ActorUserID, &d.Cadence); err != nil {
				return fmt.Errorf("store: scan due forecast: %w", err)
			}
			if d.ActorUserID != "" {
				out = append(out, d)
			}
		}
		return rows.Err()
	})
	return out, err
}
