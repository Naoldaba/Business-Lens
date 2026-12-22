package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/semantic"
	"github.com/business-lens/business-lens/internal/store"
)

// Phase 8: AI weekly summaries (docs/implementation_plan.md Phase 8; spec §3.G
// subset, §7.8). The summary is a grounded digest: it resolves each governed
// metric through the semantic layer for the current week and the prior week, and
// states the real figures and comparison periods. Every line cites its metric and
// source — nothing is invented (spec §4, §10). Generation is deterministic (no
// model call), so the summary is reproducible and free; the prose is assembled
// from the measured movements.

// summaryMetricLine is one metric's measured movement over the comparison period.
type summaryMetricLine struct {
	MetricKey   string   `json:"metric_key"`
	DisplayName string   `json:"display_name"`
	SourceName  string   `json:"source_name,omitempty"`
	Format      string   `json:"format,omitempty"`
	Unit        string   `json:"unit,omitempty"`
	Current     *float64 `json:"current,omitempty"`
	Prior       *float64 `json:"prior,omitempty"`
	DeltaPct    *float64 `json:"delta_pct,omitempty"`
	SQL         string   `json:"sql,omitempty"`
}

// buildWeeklySummary computes and stores the summary for the most recent complete
// Mon–Sun week. It is shared by the on-demand endpoint and the scheduler.
func (s *Server) buildWeeklySummary(ctx context.Context, orgID, actorUserID, correlationID string) (store.WeeklySummary, error) {
	start, end := lastCompleteWeek(time.Now().UTC())

	metrics, err := s.store.ListMetrics(ctx, orgID, actorUserID)
	if err != nil {
		return store.WeeklySummary{}, fmt.Errorf("list metrics: %w", err)
	}

	var lines []summaryMetricLine
	for _, m := range metrics {
		if m.Status != "published" || m.DatasetID == "" {
			continue
		}
		var def semantic.Definition
		_ = json.Unmarshal(m.Definition, &def)

		line := summaryMetricLine{
			MetricKey: m.MetricKey, DisplayName: m.DisplayName,
			SourceName: m.SourceName, Format: def.Format, Unit: def.Unit,
		}

		if def.TimeColumn != "" {
			// Current vs prior week over the governed time column.
			cur, errc := s.resolveMetric(ctx, orgID, actorUserID, m.ID, semantic.Request{
				From: start, To: end.AddDate(0, 0, 1),
			})
			prior, errp := s.resolveMetric(ctx, orgID, actorUserID, m.ID, semantic.Request{
				From: start.AddDate(0, 0, -7), To: start,
			})
			if errc == nil {
				line.Current = cur.Scalar
				line.SQL = cur.SQL
			}
			if errp == nil {
				line.Prior = prior.Scalar
			}
			if line.Current != nil && line.Prior != nil && *line.Prior != 0 {
				d := (*line.Current - *line.Prior) / math.Abs(*line.Prior)
				line.DeltaPct = &d
			}
		} else {
			cur, errc := s.resolveMetric(ctx, orgID, actorUserID, m.ID, semantic.Request{})
			if errc == nil {
				line.Current = cur.Scalar
				line.SQL = cur.SQL
			}
		}

		// Only include metrics that actually produced a value (never invent one).
		if line.Current != nil {
			lines = append(lines, line)
		}
		if len(lines) >= 6 {
			break
		}
	}

	headline, prose := composeSummaryProse(lines, start, end)
	payload, _ := json.Marshal(map[string]any{
		"metrics":      lines,
		"period_start": start.Format("2006-01-02"),
		"period_end":   end.Format("2006-01-02"),
	})

	return s.store.UpsertWeeklySummary(ctx, store.UpsertWeeklySummaryInput{
		OrgID: orgID, ActorUserID: actorUserID,
		PeriodStart: start, PeriodEnd: end,
		Headline: headline, Summary: prose, Payload: payload,
		CorrelationID: correlationID,
	})
}

// composeSummaryProse turns measured movements into a grounded headline and body.
// It names metrics and cites the comparison period; it labels movements as
// week-over-week changes, not causes (spec §10).
func composeSummaryProse(lines []summaryMetricLine, start, end time.Time) (headline, prose string) {
	period := fmt.Sprintf("%s – %s", start.Format("Jan 2"), end.Format("Jan 2, 2006"))
	if len(lines) == 0 {
		return "No governed KPIs to report",
			"No published metrics resolved for " + period + ". Publish a metric with a time column to see week-over-week movement here."
	}

	var sentences []string
	for _, l := range lines {
		val := formatMetricValue(l.Current, l.Format, l.Unit)
		if l.DeltaPct != nil {
			dir := "held flat"
			switch {
			case *l.DeltaPct > 0.0005:
				dir = fmt.Sprintf("rose %s WoW", formatPct(*l.DeltaPct))
			case *l.DeltaPct < -0.0005:
				dir = fmt.Sprintf("fell %s WoW", formatPct(-*l.DeltaPct))
			}
			sentences = append(sentences, fmt.Sprintf("%s was %s (%s)", l.DisplayName, val, dir))
		} else {
			sentences = append(sentences, fmt.Sprintf("%s was %s", l.DisplayName, val))
		}
	}

	// Headline from the largest mover.
	headline = fmt.Sprintf("%d governed KPIs for %s", len(lines), period)
	top := topMover(lines)
	if top != nil && top.DeltaPct != nil {
		dir := "up"
		if *top.DeltaPct < 0 {
			dir = "down"
		}
		headline = fmt.Sprintf("%s %s %s WoW", top.DisplayName, dir, formatPct(math.Abs(*top.DeltaPct)))
	}

	prose = strings.Join(sentences, "; ") + ". Figures compare " + period + " with the prior week."
	return headline, prose
}

func topMover(lines []summaryMetricLine) *summaryMetricLine {
	var best *summaryMetricLine
	var bestMag float64
	for i := range lines {
		if lines[i].DeltaPct == nil {
			continue
		}
		if m := math.Abs(*lines[i].DeltaPct); m > bestMag {
			bestMag = m
			best = &lines[i]
		}
	}
	return best
}

// --- Handlers ------------------------------------------------------------

func (s *Server) handleGetWeeklySummary(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	ws, err := s.store.LatestWeeklySummary(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusOK, map[string]any{"summary": nil})
		return
	}
	if err != nil {
		s.internalError(w, r, "get weekly summary", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"summary": ws})
}

func (s *Server) handleGenerateWeeklySummary(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	ws, err := s.buildWeeklySummary(r.Context(),
		caller.Session.OrganizationID, caller.User.ID, logging.CorrelationID(r.Context()))
	if err != nil {
		s.internalError(w, r, "generate weekly summary", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"summary": ws})
}

// --- Formatting helpers --------------------------------------------------

// lastCompleteWeek returns the most recent complete Monday–Sunday week relative
// to now (both dates at UTC midnight).
func lastCompleteWeek(now time.Time) (start, end time.Time) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	// Weekday with Monday=0.
	wd := (int(today.Weekday()) + 6) % 7
	thisMonday := today.AddDate(0, 0, -wd)
	start = thisMonday.AddDate(0, 0, -7)
	end = thisMonday.AddDate(0, 0, -1)
	return start, end
}

// formatMetricValue renders a measured value using the metric's presentation hint.
func formatMetricValue(v *float64, format, unit string) string {
	if v == nil {
		return "—"
	}
	switch format {
	case "percent":
		return formatPct(*v)
	case "currency":
		return "$" + humanizeNumber(*v)
	case "integer":
		return humanizeNumber(math.Round(*v))
	default:
		s := humanizeNumber(*v)
		if unit != "" {
			s += " " + unit
		}
		return s
	}
}

// formatPct renders a fraction as a percentage (0.064 → "6.4%").
func formatPct(frac float64) string {
	return strings.TrimSuffix(fmt.Sprintf("%.1f", frac*100), ".0") + "%"
}

// humanizeNumber renders a number compactly (1_250_000 → "1.25M").
func humanizeNumber(v float64) string {
	abs := math.Abs(v)
	switch {
	case abs >= 1_000_000_000:
		return trimZero(fmt.Sprintf("%.2f", v/1_000_000_000)) + "B"
	case abs >= 1_000_000:
		return trimZero(fmt.Sprintf("%.2f", v/1_000_000)) + "M"
	case abs >= 1_000:
		return trimZero(fmt.Sprintf("%.1f", v/1_000)) + "K"
	case v == math.Trunc(v):
		return fmt.Sprintf("%.0f", v)
	default:
		return trimZero(fmt.Sprintf("%.2f", v))
	}
}

func trimZero(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
	}
	return s
}
