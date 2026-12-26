package server

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/business-lens/business-lens/internal/semantic"
	"github.com/business-lens/business-lens/internal/store"
)

// Phase 10: the report generator (docs/implementation_plan.md Phase 10; spec
// §3.G). It resolves a report's sections in the Go plane under the org's scope —
// each governed metric through the semantic layer, the AI weekly summary, and the
// open insights — into a snapshot that carries the figures, SQL, and evidence
// behind every section (spec §4). Generation is idempotent per period.

// reportSection is one parsed section of a report definition.
type reportSection struct {
	Type      string   `json:"type"` // heading | metric | summary | insights
	Title     string   `json:"title"`
	MetricID  string   `json:"metric_id"`
	TimeGrain string   `json:"time_grain"`
	GroupBy   []string `json:"group_by"`
	ChartType string   `json:"chart_type"`
}

// generateReport builds (and stores) a snapshot of the report for the current
// cadence period. manual forces a fresh, uniquely-keyed run. It is shared by the
// on-demand endpoint and the scheduler.
func (s *Server) generateReport(ctx context.Context, orgID, actorUserID, reportID string, manual bool, correlationID string) (store.ReportRun, bool, error) {
	report, err := s.store.ReportByID(ctx, orgID, actorUserID, reportID)
	if err != nil {
		return store.ReportRun{}, false, err
	}

	var sections []reportSection
	_ = json.Unmarshal(report.Sections, &sections)

	start, end, periodKey, periodLabel := reportPeriod(report.Cadence, manual, time.Now().UTC())

	resolved := make([]map[string]any, 0, len(sections))
	for _, sec := range sections {
		resolved = append(resolved, s.resolveReportSection(ctx, orgID, actorUserID, sec, start, end))
	}

	title := fmt.Sprintf("%s — %s", report.Name, periodLabel)
	content, _ := json.Marshal(map[string]any{
		"period_label": periodLabel,
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"report_type":  report.ReportType,
		"sections":     resolved,
	})

	in := store.RecordReportRunInput{
		OrgID: orgID, ActorUserID: actorUserID, ReportID: reportID,
		PeriodKey: periodKey, Title: title, Content: content,
		NextRunAt: nextReportRun(report.Cadence, time.Now().UTC()),
		// Deliver (Phase 16): email the recipients when this run is newly created.
		Recipients: report.Recipients,
		Link:       s.cfg.AppBaseURL + "/reports",
	}
	if start != nil {
		in.PeriodStart = start
	}
	if end != nil {
		in.PeriodEnd = end
	}
	run, created, err := s.store.RecordReportRun(ctx, in)
	if err != nil {
		return store.ReportRun{}, false, err
	}
	_ = s.store.RecordAudit(ctx, orgID, actorUserID, "report.run", "report", reportID, correlationID,
		map[string]any{"period": periodKey, "new": created})
	return run, created, nil
}

// resolveReportSection turns one section into a rendered block with its data.
// Nothing is invented: a section whose governed object does not resolve carries an
// honest error instead of a value (spec §10).
func (s *Server) resolveReportSection(ctx context.Context, orgID, actorUserID string,
	sec reportSection, start, end *time.Time) map[string]any {

	out := map[string]any{"type": sec.Type, "title": sec.Title}
	switch sec.Type {
	case "heading":
		return out

	case "summary":
		if ws, err := s.store.LatestWeeklySummary(ctx, orgID, actorUserID); err == nil {
			out["data"] = map[string]any{
				"headline": ws.Headline, "summary": ws.Summary,
				"period_start": ws.PeriodStart, "period_end": ws.PeriodEnd,
			}
		} else {
			out["error"] = "No weekly summary has been generated yet."
		}
		return out

	case "insights":
		insights, err := s.store.ListInsights(ctx, orgID, actorUserID, "open", 8)
		if err != nil {
			out["error"] = "Insights could not be loaded."
			return out
		}
		list := make([]map[string]any, 0, len(insights))
		for _, i := range insights {
			list = append(list, map[string]any{
				"kind": i.Kind, "severity": i.Severity, "headline": i.Headline,
				"detail": i.Detail, "metric_key": i.MetricKey, "is_hypothesis": i.IsHypothesis,
			})
		}
		out["data"] = map[string]any{"insights": list}
		return out

	case "metric":
		if sec.MetricID == "" {
			out["error"] = "This section's metric is no longer available."
			return out
		}
		req := semantic.Request{}
		chart := sec.ChartType
		if sec.TimeGrain != "" {
			req.TimeGrain = sec.TimeGrain
			if chart == "" {
				chart = "line"
			}
			// Apply the report's period window to time-series sections.
			if start != nil {
				req.From = *start
			}
			if end != nil {
				req.To = *end
			}
		}
		if len(sec.GroupBy) > 0 {
			req.GroupBy = sec.GroupBy
			req.OrderDesc = true
			if chart == "" {
				chart = "bar"
			}
		}
		if chart == "" {
			chart = "kpi"
		}
		reading, err := s.resolveMetric(ctx, orgID, actorUserID, sec.MetricID, req)
		if err != nil {
			out["error"] = "This metric could not be resolved: " + err.Error()
			return out
		}
		title := sec.Title
		if title == "" {
			title = reading.DisplayName
		}
		out["title"] = title
		out["data"] = map[string]any{
			"status": "answer", "title": title, "chart_type": chart,
			"columns": reading.Columns, "rows": reading.Rows, "row_count": len(reading.Rows),
			"sql": reading.SQL, "metrics_used": []string{reading.MetricKey},
		}
		return out

	default:
		out["error"] = "Unknown section type."
		return out
	}
}

// reportPeriod computes the window, idempotency key, and human label for a run.
func reportPeriod(cadence string, manual bool, now time.Time) (start, end *time.Time, key, label string) {
	if manual {
		// A manual run is always a fresh snapshot keyed by the moment it ran.
		key = "manual:" + now.Format("20060102T150405")
		label = "as of " + now.Format("Jan 2, 2006 15:04 MST")
		return nil, nil, key, label
	}
	switch cadence {
	case "daily":
		y := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
		yEnd := y.AddDate(0, 0, 1)
		return &y, &yEnd, y.Format("2006-01-02"), y.Format("Jan 2, 2006")
	case "monthly":
		firstThis := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		s := firstThis.AddDate(0, -1, 0)
		return &s, &firstThis, s.Format("2006-01"), s.Format("January 2006")
	default: // weekly
		ws, we := lastCompleteWeek(now)
		weExcl := we.AddDate(0, 0, 1)
		y, wk := ws.ISOWeek()
		return &ws, &weExcl, fmt.Sprintf("%d-W%02d", y, wk),
			fmt.Sprintf("%s – %s", ws.Format("Jan 2"), we.Format("Jan 2, 2006"))
	}
}

// nextReportRun schedules the next generation after the current cadence period.
func nextReportRun(cadence string, now time.Time) *time.Time {
	var t time.Time
	switch cadence {
	case "daily":
		t = now.Add(24 * time.Hour)
	case "monthly":
		t = now.AddDate(0, 1, 0)
	case "weekly":
		t = now.Add(7 * 24 * time.Hour)
	default: // manual
		return nil
	}
	return &t
}
