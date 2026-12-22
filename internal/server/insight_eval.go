package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/business-lens/business-lens/internal/semantic"
	"github.com/business-lens/business-lens/internal/store"
	aiv1 "github.com/business-lens/business-lens/proto/gen/go/businesslens/v1"
)

// Phase 9: the insight engine (docs/implementation_plan.md Phase 9; spec §3.E,
// §10). It resolves each published, time-aware governed metric to a bounded
// monthly series through the semantic layer — business rows stay in the Go plane —
// sends only those aggregated figures to the Python detector, and stores each
// returned signal idempotently as a hypothesis. A new signal whose metric has an
// enabled anomaly alert that it meets in severity fires that alert into the Phase 8
// inbox, so detection and notification share one path.

// insightSeriesGrain is the bucketing the engine analyses metrics at. Monthly
// buckets give enough points for trend/seasonality without unbounded history.
const insightSeriesGrain = "month"

// insightSeverityRank orders severities for the anomaly-alert gate and triage.
var insightSeverityRank = map[string]int{"info": 0, "warning": 1, "critical": 2}

// insightSweepOutcome summarizes one org's generation pass (for the on-demand API).
type insightSweepOutcome struct {
	SeriesAnalyzed int
	Detected       int
	New            int
	AlertsFired    int
}

// generateInsights runs detection for one org under the given actor's scope. It is
// shared by the on-demand endpoint and the scheduler.
func (s *Server) generateInsights(ctx context.Context, orgID, actorUserID, correlationID string) (insightSweepOutcome, error) {
	var out insightSweepOutcome
	if s.ai == nil {
		return out, fmt.Errorf("the AI service is not configured")
	}

	metrics, err := s.store.ListMetrics(ctx, orgID, actorUserID)
	if err != nil {
		return out, fmt.Errorf("list metrics: %w", err)
	}
	targets, _ := s.store.ListTargets(ctx, orgID, actorUserID)
	targetByMetric := map[string]store.MetricTarget{}
	for _, t := range targets {
		targetByMetric[t.MetricID] = t
	}

	idByKey := map[string]string{}
	var series []*aiv1.MetricSeries
	for _, m := range metrics {
		if m.Status != "published" || m.DatasetID == "" {
			continue
		}
		var def semantic.Definition
		if json.Unmarshal(m.Definition, &def) != nil || def.TimeColumn == "" {
			continue // only time-aware metrics have a series to analyse
		}
		reading, err := s.resolveMetric(ctx, orgID, actorUserID, m.ID, semantic.Request{
			TimeGrain: insightSeriesGrain,
		})
		if err != nil {
			s.logger.WarnContext(ctx, "insights: resolve metric failed", "metric", m.MetricKey, "error", err)
			continue
		}
		pts := seriesPoints(reading.Rows)
		if len(pts) < 4 {
			continue
		}
		idByKey[m.MetricKey] = m.ID
		ms := &aiv1.MetricSeries{
			MetricKey:   m.MetricKey,
			DisplayName: m.DisplayName,
			Format:      reading.Format,
			Unit:        reading.Unit,
			Grain:       insightSeriesGrain,
			Points:      pts,
		}
		if t, ok := targetByMetric[m.ID]; ok {
			ms.HasTarget = true
			ms.Target = t.TargetValue
			ms.TargetComparison = t.Comparison
		}
		series = append(series, ms)
		if len(series) >= 40 {
			break
		}
	}
	out.SeriesAnalyzed = len(series)
	if len(series) == 0 {
		return out, nil
	}

	resp, err := s.ai.DetectInsights(ctx, &aiv1.DetectInsightsRequest{Series: series})
	if err != nil {
		return out, fmt.Errorf("detect insights: %w", err)
	}
	out.Detected = len(resp.GetInsights())

	for _, in := range resp.GetInsights() {
		metricID := idByKey[in.GetMetricKey()]
		periodKey := insightPeriodKey(in)
		payload, _ := json.Marshal(map[string]any{
			"value":              in.GetValue(),
			"baseline":           in.GetBaseline(),
			"delta_pct":          in.GetDeltaPct(),
			"score":              in.GetScore(),
			"grain":              insightSeriesGrain,
			"related_metric_key": in.GetRelatedMetricKey(),
			"method_version":     resp.GetMethodVersion(),
		})
		created, err := s.store.RecordInsight(ctx, store.RecordInsightInput{
			OrgID: orgID, ActorUserID: actorUserID,
			MetricID: metricID, MetricKey: in.GetMetricKey(),
			Kind: in.GetKind(), Severity: in.GetSeverity(),
			Headline: in.GetHeadline(), Detail: in.GetDetail(),
			IsHypothesis: in.GetIsHypothesis(), Payload: payload, PeriodKey: periodKey,
		})
		if err != nil {
			s.logger.WarnContext(ctx, "insights: record failed", "metric", in.GetMetricKey(), "error", err)
			continue
		}
		if !created {
			continue
		}
		out.New++
		if metricID != "" && s.fireAnomalyAlerts(ctx, orgID, actorUserID, metricID, in, periodKey) {
			out.AlertsFired++
		}
	}

	_ = s.store.RecordAudit(ctx, orgID, actorUserID, "insights.generated", "organization",
		orgID, correlationID, map[string]any{
			"series": out.SeriesAnalyzed, "detected": out.Detected, "new": out.New,
			"method_version": resp.GetMethodVersion(),
		})
	return out, nil
}

// fireAnomalyAlerts records an alert event for each enabled anomaly alert on the
// metric whose min_severity the signal meets, reusing the Phase 8 idempotent inbox
// path. Returns whether any alert fired.
func (s *Server) fireAnomalyAlerts(ctx context.Context, orgID, actorUserID, metricID string,
	in *aiv1.DetectedInsight, periodKey string) bool {

	alerts, err := s.store.AnomalyAlertsForMetric(ctx, orgID, actorUserID, metricID)
	if err != nil || len(alerts) == 0 {
		return false
	}
	sev := insightSeverityRank[in.GetSeverity()]
	fired := false
	for _, a := range alerts {
		if sev < insightSeverityRank[a.MinSeverity] {
			continue
		}
		value := in.GetValue()
		created, err := s.store.RecordEvaluation(ctx, store.RecordEvaluationInput{
			OrgID: orgID, ActorUserID: actorUserID, AlertID: a.ID,
			PeriodKey: "anomaly:" + in.GetKind() + ":" + periodKey,
			Status:    "breach", Value: &value, Threshold: 0, Comparison: "anomaly",
			Message:   in.GetHeadline(), NextRunAt: time.Now().UTC().Add(24 * time.Hour),
		})
		if err == nil && created {
			fired = true
			s.logger.InfoContext(ctx, "anomaly alert fired",
				"alert_id", a.ID, "metric", in.GetMetricKey(), "severity", in.GetSeverity(),
				"recipients", a.Recipients)
		}
	}
	return fired
}

// seriesPoints converts resolved [period, value] rows into proto series points,
// skipping any row without a usable numeric value.
func seriesPoints(rows []map[string]any) []*aiv1.SeriesPoint {
	out := make([]*aiv1.SeriesPoint, 0, len(rows))
	for _, r := range rows {
		v, ok := toFloat(r["value"])
		if !ok {
			continue
		}
		out = append(out, &aiv1.SeriesPoint{Period: fmt.Sprint(r["period"]), Value: v})
	}
	return out
}

// insightPeriodKey is the idempotency bucket for a signal: its anchored period for
// metric signals, or the related metric for a cross-metric correlation.
func insightPeriodKey(in *aiv1.DetectedInsight) string {
	if in.GetKind() == "correlation" {
		return "corr:" + in.GetRelatedMetricKey()
	}
	p := strings.TrimSpace(in.GetPeriod())
	if p == "" {
		p = time.Now().UTC().Format("2006-01")
	}
	return p
}
