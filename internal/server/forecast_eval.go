package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/business-lens/business-lens/internal/semantic"
	"github.com/business-lens/business-lens/internal/store"
	aiv1 "github.com/business-lens/business-lens/proto/gen/go/businesslens/v1"
)

// Phase 11: the forecast engine (docs/implementation_plan.md Phase 11; spec §3.F,
// §10). It resolves a time-aware governed metric to a bounded series through the
// semantic layer — business rows stay in the Go plane — asks the Python AI service
// to project it forward, and assembles a snapshot that carries recent history, the
// predicted points with their confidence band and scenarios, and the assumptions.
// A projection is always an estimate, never a fact: the band and assumptions make
// that explicit, and a metric with too little history yields an honest "cannot
// forecast" rather than an invented number.

// forecastHistoryPoints bounds how much recent history travels to the model and the
// UI. Enough for trend + seasonality without unbounded series.
const forecastHistoryPoints = 36

// forecastBuild is the assembled projection: the content body for storage/display
// plus the headline fields the handlers echo.
type forecastBuild struct {
	Content      map[string]any
	Method       string
	BacktestMAPE float64
	OK           bool
	Reason       string
}

// buildForecast resolves the metric to a series and projects it forward. It never
// invents data: if the metric is not time-aware or has too little history, it
// returns OK=false with a reason the caller surfaces honestly (spec §10).
func (s *Server) buildForecast(ctx context.Context, orgID, actorUserID, metricID, grain string,
	horizon int, confidence, adjustment float64) (forecastBuild, error) {

	if s.ai == nil {
		return forecastBuild{}, fmt.Errorf("the AI service is not configured")
	}
	if grain == "" {
		grain = "month"
	}

	reading, err := s.resolveMetric(ctx, orgID, actorUserID, metricID, semantic.Request{TimeGrain: grain})
	if err != nil {
		return forecastBuild{}, err
	}
	pts := seriesPoints(reading.Rows)

	series := &aiv1.MetricSeries{
		MetricKey:   reading.MetricKey,
		DisplayName: reading.DisplayName,
		Format:      reading.Format,
		Unit:        reading.Unit,
		Grain:       grain,
		Points:      pts,
	}
	resp, err := s.ai.Forecast(ctx, &aiv1.ForecastRequest{
		Series: series, Horizon: int32(horizon), Confidence: confidence, AdjustmentPct: adjustment,
	})
	if err != nil {
		return forecastBuild{}, fmt.Errorf("forecast: %w", err)
	}

	history := recentHistory(reading.Rows, forecastHistoryPoints)
	content := map[string]any{
		"metric_id":       metricID,
		"metric_key":      reading.MetricKey,
		"metric_name":     reading.DisplayName,
		"format":          reading.Format,
		"unit":            reading.Unit,
		"grain":           grain,
		"horizon":         horizon,
		"confidence":      confidence,
		"adjustment_pct":  adjustment,
		"ok":              resp.GetOk(),
		"reason":          resp.GetReason(),
		"method":          resp.GetMethod(),
		"method_version":  resp.GetMethodVersion(),
		"backtest_mape":   resp.GetBacktestMape(),
		"backtest_points": resp.GetBacktestPoints(),
		"assumptions":     resp.GetAssumptions(),
		"history":         history,
		"points":          forecastPointsJSON(resp.GetPoints()),
		"scenarios":       forecastScenariosJSON(resp.GetScenarios()),
		"generated_at":    time.Now().UTC().Format(time.RFC3339),
	}

	return forecastBuild{
		Content: content, Method: resp.GetMethod(), BacktestMAPE: resp.GetBacktestMape(),
		OK: resp.GetOk(), Reason: resp.GetReason(),
	}, nil
}

// generateForecastRun builds and stores a snapshot of a saved forecast for the
// current cadence period. manual forces a fresh, uniquely-keyed run. Shared by the
// on-demand endpoint and the scheduler.
func (s *Server) generateForecastRun(ctx context.Context, orgID, actorUserID, forecastID string,
	manual bool, correlationID string) (store.ForecastRun, bool, error) {

	f, err := s.store.ForecastByID(ctx, orgID, actorUserID, forecastID)
	if err != nil {
		return store.ForecastRun{}, false, err
	}
	build, err := s.buildForecast(ctx, orgID, actorUserID, f.MetricID, f.Grain, f.Horizon,
		f.Confidence, f.AdjustmentPct)
	if err != nil {
		return store.ForecastRun{}, false, err
	}
	content, _ := json.Marshal(build.Content)
	_, _, periodKey, _ := reportPeriod(f.Cadence, manual, time.Now().UTC())

	run, created, err := s.store.RecordForecastRun(ctx, store.RecordForecastRunInput{
		OrgID: orgID, ActorUserID: actorUserID, ForecastID: forecastID, MetricID: f.MetricID,
		Grain: f.Grain, Horizon: f.Horizon, Method: build.Method, BacktestMAPE: build.BacktestMAPE,
		Content: content, PeriodKey: periodKey, NextRunAt: nextReportRun(f.Cadence, time.Now().UTC()),
	})
	if err != nil {
		return store.ForecastRun{}, false, err
	}
	_ = s.store.RecordAudit(ctx, orgID, actorUserID, "forecast.run", "forecast", forecastID,
		correlationID, map[string]any{"period": periodKey, "new": created, "method": build.Method})
	return run, created, nil
}

// forecastAccuracy compares a forecast's previously-predicted points against the
// metric's actuals now that those periods have elapsed — genuine forecast-vs-actual
// tracking (spec §3.F). It uses the EARLIEST prediction for each period (the
// furthest-ahead call), so the accuracy reflects real lead-time forecasting.
func (s *Server) forecastAccuracy(ctx context.Context, orgID, actorUserID string,
	f store.Forecast) (map[string]any, error) {

	runs, err := s.store.ListForecastRuns(ctx, orgID, actorUserID, f.ID, 200)
	if err != nil {
		return nil, err
	}
	// Walk runs oldest → newest, keeping the first prediction seen for each period.
	sort.Slice(runs, func(i, j int) bool { return runs[i].CreatedAt.Before(runs[j].CreatedAt) })
	predicted := map[string]float64{}
	predictedAt := map[string]time.Time{}
	for _, r := range runs {
		full, err := s.store.ForecastRunByID(ctx, orgID, actorUserID, r.ID)
		if err != nil {
			continue
		}
		var body struct {
			Points []struct {
				Period   string  `json:"period"`
				Expected float64 `json:"expected"`
			} `json:"points"`
		}
		if json.Unmarshal(full.Content, &body) != nil {
			continue
		}
		for _, p := range body.Points {
			key := normalizePeriod(p.Period)
			if key == "" {
				continue
			}
			if _, seen := predicted[key]; !seen {
				predicted[key] = p.Expected
				predictedAt[key] = r.CreatedAt
			}
		}
	}
	if len(predicted) == 0 {
		return map[string]any{"available": false, "reason": "No forecast snapshots yet — run this forecast over time to build an accuracy track record."}, nil
	}

	// Resolve the metric's actuals and match on period.
	reading, err := s.resolveMetric(ctx, orgID, actorUserID, f.MetricID, semantic.Request{TimeGrain: f.Grain})
	if err != nil {
		return map[string]any{"available": false, "reason": "The metric could not be resolved for comparison."}, nil
	}
	actuals := map[string]float64{}
	for _, row := range reading.Rows {
		if v, ok := toFloat(row["value"]); ok {
			actuals[normalizePeriod(fmt.Sprint(row["period"]))] = v
		}
	}

	type cmp struct {
		Period    string  `json:"period"`
		Predicted float64 `json:"predicted"`
		Actual    float64 `json:"actual"`
		ErrorPct  float64 `json:"error_pct"`
	}
	var compared []cmp
	var sumAbsPct float64
	for period, pred := range predicted {
		act, ok := actuals[period]
		if !ok {
			continue // not yet actual (still in the future)
		}
		var errPct float64
		if act != 0 {
			errPct = (pred - act) / math.Abs(act)
		}
		compared = append(compared, cmp{Period: period, Predicted: pred, Actual: act, ErrorPct: errPct})
		sumAbsPct += math.Abs(errPct)
	}
	if len(compared) == 0 {
		return map[string]any{"available": false, "reason": "No predicted periods have become actual yet — check back after the next period closes."}, nil
	}
	sort.Slice(compared, func(i, j int) bool { return compared[i].Period < compared[j].Period })

	return map[string]any{
		"available":   true,
		"matched":     len(compared),
		"mape":        (sumAbsPct / float64(len(compared))) * 100,
		"comparisons": compared,
	}, nil
}

// --- helpers --------------------------------------------------------------

// recentHistory returns the last n [period,value] rows as a UI-friendly slice.
func recentHistory(rows []map[string]any, n int) []map[string]any {
	start := 0
	if len(rows) > n {
		start = len(rows) - n
	}
	out := make([]map[string]any, 0, len(rows)-start)
	for _, r := range rows[start:] {
		v, ok := toFloat(r["value"])
		if !ok {
			continue
		}
		out = append(out, map[string]any{"period": normalizePeriod(fmt.Sprint(r["period"])), "value": v})
	}
	return out
}

func forecastPointsJSON(points []*aiv1.ForecastPoint) []map[string]any {
	out := make([]map[string]any, 0, len(points))
	for _, p := range points {
		out = append(out, map[string]any{
			"period": p.GetPeriod(), "expected": p.GetExpected(),
			"lower": p.GetLower(), "upper": p.GetUpper(),
			"best": p.GetBest(), "worst": p.GetWorst(),
		})
	}
	return out
}

func forecastScenariosJSON(scenarios []*aiv1.ForecastScenario) []map[string]any {
	out := make([]map[string]any, 0, len(scenarios))
	for _, sc := range scenarios {
		out = append(out, map[string]any{
			"name": sc.GetName(), "total": sc.GetTotal(),
			"final": sc.GetFinal(), "note": sc.GetNote(),
		})
	}
	return out
}

// normalizePeriod reduces a period label to its date part so a predicted period and
// a resolved actual match regardless of timestamp formatting ("2026-01-01T00:00:00Z"
// and "2026-01-01" both become "2026-01-01").
func normalizePeriod(label string) string {
	s := strings.TrimSpace(label)
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}
