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

// Phase 12: the agent runtime (docs/implementation_plan.md Phase 12; spec §3.I, §10).
//
// An agent run is bounded (a step budget), read-only (it resolves governed metrics
// and reads detected insights through the same Go-plane paths every surface uses),
// and fully logged (every step is written to agent_steps). It NEVER performs a
// consequential action: anything outward-facing becomes an agent_approval awaiting a
// human — human-controlled autonomy. Findings an agent surfaces are hypotheses to
// investigate, never confirmed causes (spec §10).

// agentConfig is the parsed scope/options of an agent definition.
type agentConfig struct {
	MetricIDs     []string `json:"metric_ids"`
	FocusMetricID string   `json:"focus_metric_id"`
	Recipients    []string `json:"recipients"`
}

// agentProposal is a consequential action the agent would take, but may not perform
// itself — it becomes an approval a human must authorize.
type agentProposal struct {
	ActionType string
	Title      string
	Detail     string
	Payload    map[string]any
}

// runState tracks a single run's step budget and counters.
type runState struct {
	s           *Server
	ctx         context.Context
	orgID       string
	actorUserID string
	runID       string
	maxSteps    int
	seq         int
	overBudget  bool
}

// step logs one step unless the budget is exhausted, in which case it records a
// single "note" that the budget was reached and then drops further steps.
func (r *runState) step(stepType, title, detail string, data map[string]any) {
	if r.seq >= r.maxSteps {
		if !r.overBudget {
			r.overBudget = true
			b, _ := json.Marshal(data)
			_ = r.s.store.AppendAgentStep(r.ctx, r.orgID, r.actorUserID, r.runID, r.seq,
				"note", "Step budget reached",
				fmt.Sprintf("The agent stopped after its %d-step budget.", r.maxSteps), b)
			r.seq++
		}
		return
	}
	b, _ := json.Marshal(data)
	if err := r.s.store.AppendAgentStep(r.ctx, r.orgID, r.actorUserID, r.runID, r.seq,
		stepType, title, detail, b); err != nil {
		r.s.logger.WarnContext(r.ctx, "agent: append step failed", "run", r.runID, "error", err)
		return
	}
	r.seq++
}

// runAgent executes one agent run end to end: it opens a run, logs a plan, dispatches
// by type, records any proposed actions as pending approvals, and finishes the run.
// It is shared by the on-demand endpoint and the scheduler.
func (s *Server) runAgent(ctx context.Context, orgID, actorUserID, agentID, trigger, correlationID string) (store.AgentRun, error) {
	agent, err := s.store.AgentByID(ctx, orgID, actorUserID, agentID)
	if err != nil {
		return store.AgentRun{}, err
	}
	var cfg agentConfig
	_ = json.Unmarshal(agent.Config, &cfg)

	runID, err := s.store.StartAgentRun(ctx, orgID, actorUserID, agentID, trigger)
	if err != nil {
		return store.AgentRun{}, err
	}
	rs := &runState{s: s, ctx: ctx, orgID: orgID, actorUserID: actorUserID, runID: runID, maxSteps: agent.MaxSteps}

	rs.step("plan", "Plan", fmt.Sprintf("%s agent \"%s\". Goal: %s", agent.AgentType, agent.Name,
		orDash(agent.Goal)), map[string]any{"agent_type": agent.AgentType, "trigger": trigger})

	var summary string
	var proposals []agentProposal
	switch agent.AgentType {
	case "monitoring":
		summary, proposals = s.runMonitoring(rs, cfg)
	case "briefing":
		summary, proposals = s.runBriefing(rs, cfg)
	case "investigation":
		summary, proposals = s.runInvestigation(rs, cfg)
	default:
		summary = "Unknown agent type."
	}

	// Record proposed consequential actions as pending approvals (never executed).
	proposalsCount := 0
	for _, p := range proposals {
		if !agent.CanProposeActions {
			rs.step("note", "Action withheld",
				fmt.Sprintf("The agent would propose: %s — but it is not permitted to propose "+
					"actions, so nothing was queued.", p.Title), map[string]any{"action_type": p.ActionType})
			continue
		}
		payload, _ := json.Marshal(p.Payload)
		if _, err := s.store.CreateApproval(ctx, store.CreateApprovalInput{
			OrgID: orgID, ActorUserID: actorUserID, AgentID: agentID, RunID: runID,
			ActionType: p.ActionType, Title: p.Title, Detail: p.Detail, Payload: payload,
		}); err != nil {
			s.logger.WarnContext(ctx, "agent: create approval failed", "run", runID, "error", err)
			continue
		}
		proposalsCount++
		rs.step("proposal", "Proposed action (needs approval)",
			p.Title+" — "+p.Detail, map[string]any{"action_type": p.ActionType})
	}

	if summary == "" {
		summary = "Run complete."
	}
	if proposalsCount > 0 {
		summary += fmt.Sprintf(" %d action%s awaiting approval.", proposalsCount, plural(proposalsCount))
	}

	finish := store.FinishAgentRunInput{
		OrgID: orgID, ActorUserID: actorUserID, AgentID: agentID, RunID: runID,
		Status: "completed", Summary: summary, StepsCount: rs.seq, ProposalsCount: proposalsCount,
		CorrelationID: correlationID,
	}
	if err := s.store.FinishAgentRun(ctx, finish, nextAgentRun(agent.Cadence, time.Now().UTC())); err != nil {
		return store.AgentRun{}, err
	}

	run, _, err := s.store.AgentRunByID(ctx, orgID, actorUserID, runID)
	if err != nil {
		return store.AgentRun{}, err
	}
	return run, nil
}

// --- monitoring ----------------------------------------------------------

// runMonitoring checks each scoped KPI's current value against its governed target
// and open insights, and surfaces what needs attention. It proposes a notification
// only when something is off (and the agent is permitted to propose actions).
func (s *Server) runMonitoring(rs *runState, cfg agentConfig) (string, []agentProposal) {
	metrics := s.scopedMetrics(rs, cfg, false)
	if len(metrics) == 0 {
		rs.step("note", "Nothing to monitor", "No published metrics are in scope.", nil)
		return "No metrics in scope to monitor.", nil
	}

	targets, _ := s.store.ListTargets(rs.ctx, rs.orgID, rs.actorUserID)
	targetByMetric := map[string]store.MetricTarget{}
	for _, t := range targets {
		targetByMetric[t.MetricID] = t
	}
	openInsights, _ := s.store.ListInsights(rs.ctx, rs.orgID, rs.actorUserID, "open", 200)
	insightsByMetric := map[string][]store.Insight{}
	for _, in := range openInsights {
		if in.MetricID != "" {
			insightsByMetric[in.MetricID] = append(insightsByMetric[in.MetricID], in)
		}
	}

	checked, attention := 0, 0
	var findings []string
	for _, m := range metrics {
		if rs.seq >= rs.maxSteps {
			break
		}
		reading, err := s.resolveMetric(rs.ctx, rs.orgID, rs.actorUserID, m.ID, semantic.Request{})
		if err != nil {
			rs.step("error", "Could not read "+m.DisplayName, err.Error(), map[string]any{"metric_key": m.MetricKey})
			continue
		}
		checked++
		valStr := formatMetricValue(reading.Scalar, reading.Format, reading.Unit)

		var notes []string
		if t, ok := targetByMetric[m.ID]; ok && reading.Scalar != nil {
			off := (t.Comparison == "gte" && *reading.Scalar < t.TargetValue) ||
				(t.Comparison == "lte" && *reading.Scalar > t.TargetValue)
			if off {
				rel := "below"
				if t.Comparison == "lte" {
					rel = "above"
				}
				notes = append(notes, fmt.Sprintf("%s its target of %s", rel,
					formatMetricValue(&t.TargetValue, reading.Format, reading.Unit)))
			}
		}
		if sigs := insightsByMetric[m.ID]; len(sigs) > 0 {
			notes = append(notes, fmt.Sprintf("%d open signal%s", len(sigs), plural(len(sigs))))
		}

		if len(notes) > 0 {
			attention++
			findings = append(findings, fmt.Sprintf("%s (%s): %s", m.DisplayName, valStr, strings.Join(notes, "; ")))
			rs.step("finding", m.DisplayName+" needs attention",
				fmt.Sprintf("%s is %s — %s.", m.DisplayName, valStr, strings.Join(notes, "; ")),
				map[string]any{"metric_key": m.MetricKey, "value": valStr, "sql": reading.SQL})
		} else {
			rs.step("metric", m.DisplayName+" is on track",
				fmt.Sprintf("%s = %s, no target breach or open signal.", m.DisplayName, valStr),
				map[string]any{"metric_key": m.MetricKey, "value": valStr, "sql": reading.SQL})
		}
	}

	summary := fmt.Sprintf("Monitored %d metric%s; %d need attention.", checked, plural(checked), attention)
	var proposals []agentProposal
	if attention > 0 {
		proposals = append(proposals, agentProposal{
			ActionType: "notify",
			Title:      fmt.Sprintf("Notify %s of %d metric%s needing attention", recipientsLabel(cfg.Recipients), attention, plural(attention)),
			Detail:     "Send the monitoring findings below to the configured recipients.",
			Payload:    map[string]any{"recipients": cfg.Recipients, "findings": findings},
		})
	}
	return summary, proposals
}

// --- briefing ------------------------------------------------------------

// runBriefing compiles a plain-language briefing of the scoped KPIs' latest values
// and period-over-period movement, and proposes sending it to recipients.
func (s *Server) runBriefing(rs *runState, cfg agentConfig) (string, []agentProposal) {
	metrics := s.scopedMetrics(rs, cfg, false)
	if len(metrics) == 0 {
		rs.step("note", "Nothing to brief", "No published metrics are in scope.", nil)
		return "No metrics in scope to brief.", nil
	}

	var lines []string
	for _, m := range metrics {
		if rs.seq >= rs.maxSteps {
			break
		}
		reading, err := s.resolveMetric(rs.ctx, rs.orgID, rs.actorUserID, m.ID, semantic.Request{})
		if err != nil {
			rs.step("error", "Could not read "+m.DisplayName, err.Error(), map[string]any{"metric_key": m.MetricKey})
			continue
		}
		valStr := formatMetricValue(reading.Scalar, reading.Format, reading.Unit)
		line := fmt.Sprintf("%s: %s", m.DisplayName, valStr)
		lines = append(lines, line)
		rs.step("metric", m.DisplayName, line,
			map[string]any{"metric_key": m.MetricKey, "value": valStr, "sql": reading.SQL})
	}

	briefing := "Business briefing (" + time.Now().UTC().Format("Jan 2, 2006") + "):\n" + strings.Join(lines, "\n")
	rs.step("finding", "Briefing compiled",
		fmt.Sprintf("Compiled a briefing over %d metric%s.", len(lines), plural(len(lines))),
		map[string]any{"briefing": briefing})

	summary := fmt.Sprintf("Briefing compiled over %d metric%s.", len(lines), plural(len(lines)))
	proposals := []agentProposal{{
		ActionType: "send_briefing",
		Title:      fmt.Sprintf("Send this briefing to %s", recipientsLabel(cfg.Recipients)),
		Detail:     "Deliver the compiled briefing to the configured recipients.",
		Payload:    map[string]any{"recipients": cfg.Recipients, "briefing": briefing},
	}}
	return summary, proposals
}

// --- investigation -------------------------------------------------------

// runInvestigation gathers evidence around a focus metric: it resolves the metric's
// recent series and runs statistical detection over it (and its scoped peers) to
// surface correlations and movements. Every signal is labelled a hypothesis, never a
// confirmed cause (spec §10).
func (s *Server) runInvestigation(rs *runState, cfg agentConfig) (string, []agentProposal) {
	metrics := s.scopedMetrics(rs, cfg, true)
	if len(metrics) == 0 {
		rs.step("note", "Nothing to investigate", "No time-aware published metrics are in scope.", nil)
		return "No time-aware metrics in scope to investigate.", nil
	}

	if s.ai == nil {
		rs.step("error", "AI service unavailable", "Investigation needs the AI service.", nil)
		return "The AI service is not configured.", nil
	}

	idByKey := map[string]string{}
	var seriesList []*aiv1.MetricSeries
	for _, m := range metrics {
		if rs.seq >= rs.maxSteps {
			break
		}
		reading, err := s.resolveMetric(rs.ctx, rs.orgID, rs.actorUserID, m.ID, semantic.Request{TimeGrain: insightSeriesGrain})
		if err != nil {
			rs.step("error", "Could not read "+m.DisplayName, err.Error(), map[string]any{"metric_key": m.MetricKey})
			continue
		}
		pts := seriesPoints(reading.Rows)
		if len(pts) < 4 {
			rs.step("note", m.DisplayName+": not enough history",
				"Fewer than 4 periods — skipped.", map[string]any{"metric_key": m.MetricKey})
			continue
		}
		idByKey[m.MetricKey] = m.ID
		rs.step("query", "Read "+m.DisplayName+" series",
			fmt.Sprintf("Resolved %d monthly points for %s.", len(pts), m.DisplayName),
			map[string]any{"metric_key": m.MetricKey, "points": len(pts), "sql": reading.SQL})
		seriesList = append(seriesList, &aiv1.MetricSeries{
			MetricKey: m.MetricKey, DisplayName: m.DisplayName, Format: reading.Format,
			Unit: reading.Unit, Grain: insightSeriesGrain, Points: pts,
		})
	}
	if len(seriesList) == 0 {
		return "No metric had enough history to investigate.", nil
	}

	resp, err := s.ai.DetectInsights(rs.ctx, &aiv1.DetectInsightsRequest{Series: seriesList})
	if err != nil {
		rs.step("error", "Detection failed", err.Error(), nil)
		return "Investigation could not run detection.", nil
	}

	found := 0
	critical := 0
	for _, in := range resp.GetInsights() {
		if rs.seq >= rs.maxSteps {
			break
		}
		found++
		if in.GetSeverity() == "critical" {
			critical++
		}
		rs.step("insight", in.GetHeadline(),
			in.GetDetail()+" (hypothesis — investigate before acting.)",
			map[string]any{
				"metric_key": in.GetMetricKey(), "kind": in.GetKind(), "severity": in.GetSeverity(),
				"related_metric_key": in.GetRelatedMetricKey(), "is_hypothesis": true,
			})
	}

	rs.step("finding", "Investigation complete",
		fmt.Sprintf("Surfaced %d statistical signal%s across %d metric%s — all hypotheses, not confirmed causes.",
			found, plural(found), len(seriesList), plural(len(seriesList))),
		map[string]any{"signals": found, "critical": critical})

	summary := fmt.Sprintf("Investigated %d metric%s and surfaced %d hypothesis signal%s.",
		len(seriesList), plural(len(seriesList)), found, plural(found))

	var proposals []agentProposal
	if critical > 0 {
		proposals = append(proposals, agentProposal{
			ActionType: "escalate",
			Title:      fmt.Sprintf("Escalate %d critical finding%s to %s", critical, plural(critical), recipientsLabel(cfg.Recipients)),
			Detail:     "Share the critical hypotheses from this investigation for human review.",
			Payload:    map[string]any{"recipients": cfg.Recipients, "critical": critical},
		})
	}
	return summary, proposals
}

// --- helpers --------------------------------------------------------------

// scopedMetrics returns the agent's in-scope published metrics. With configured ids
// it uses those; otherwise every published metric. timeAwareOnly keeps only metrics
// that have a time column (for series-based work). The result is bounded.
func (s *Server) scopedMetrics(rs *runState, cfg agentConfig, timeAwareOnly bool) []store.Metric {
	all, err := s.store.ListMetrics(rs.ctx, rs.orgID, rs.actorUserID)
	if err != nil {
		return nil
	}
	want := map[string]bool{}
	for _, mid := range cfg.MetricIDs {
		want[mid] = true
	}
	if cfg.FocusMetricID != "" {
		want[cfg.FocusMetricID] = true
	}
	var out []store.Metric
	for _, m := range all {
		if m.Status != "published" || m.DatasetID == "" {
			continue
		}
		if len(want) > 0 && !want[m.ID] {
			continue
		}
		if timeAwareOnly {
			var def semantic.Definition
			if json.Unmarshal(m.Definition, &def) != nil || def.TimeColumn == "" {
				continue
			}
		}
		out = append(out, m)
		if len(out) >= 40 {
			break
		}
	}
	return out
}

// nextAgentRun schedules the next run after the current cadence period.
func nextAgentRun(cadence string, now time.Time) *time.Time {
	var t time.Time
	switch cadence {
	case "hourly":
		t = now.Add(time.Hour)
	case "daily":
		t = now.Add(24 * time.Hour)
	case "weekly":
		t = now.Add(7 * 24 * time.Hour)
	default: // manual
		return nil
	}
	return &t
}

func recipientsLabel(recipients []string) string {
	if len(recipients) == 0 {
		return "the configured recipients"
	}
	if len(recipients) == 1 {
		return recipients[0]
	}
	return fmt.Sprintf("%d recipients", len(recipients))
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}
