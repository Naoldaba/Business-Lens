package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/business-lens/business-lens/internal/semantic"
	"github.com/business-lens/business-lens/internal/store"
)

// Phase 13: the controlled-action runtime (docs/implementation_plan.md Phase 13;
// spec §3.J, §4, §10).
//
// Every controlled action is previewed before approval, executed only after an
// explicit human decision, and reversible where the effect supports it. Outward
// delivery (email/Slack/webhook) is recorded as logged intent — consistent with
// the deferred delivery of Phases 8/10/12; the one action with a real in-system
// effect is create_task, which inserts (and on rollback cancels) a task.

// actionPayload is the shape the UI/workflows send and we persist.
type actionPayload struct {
	// create_task
	TaskTitle  string `json:"task_title,omitempty"`
	TaskDetail string `json:"task_detail,omitempty"`
	Priority   string `json:"priority,omitempty"`
	// outward messages
	Subject string `json:"subject,omitempty"`
	Body    string `json:"body,omitempty"`
	// push_metric / push_summary
	MetricID string `json:"metric_id,omitempty"`
	// idempotency for workflow-created requests
	PeriodKey string `json:"period_key,omitempty"`
	// provenance passthrough
	SourceType string `json:"source_type,omitempty"`
	SourceRef  string `json:"source_ref,omitempty"`
}

var validActionTypes = map[string]bool{
	"create_task": true, "draft_email": true, "draft_notification": true,
	"push_summary": true, "push_metric": true, "trigger_workflow": true,
}

// actionTypeLabel is a human label for an action type.
func actionTypeLabel(t string) string {
	switch t {
	case "create_task":
		return "Create follow-up task"
	case "draft_email":
		return "Draft email"
	case "draft_notification":
		return "Draft notification"
	case "push_summary":
		return "Push summary to connected tool"
	case "push_metric":
		return "Push metric to connected tool"
	case "trigger_workflow":
		return "Triggered workflow action"
	}
	return t
}

// isReversible reports whether an executed action of this type can be rolled back.
// Only the internal task effect is reversible; outward delivery is not.
func isReversible(actionType string) bool { return actionType == "create_task" }

// buildActionPreview computes a dry-run description of what an action WOULD do,
// with no side effects — the human reviews this before approving (spec §3.J).
func (s *Server) buildActionPreview(ctx context.Context, orgID, actorUserID, actionType string,
	p actionPayload, dest *store.ActionDestination) map[string]any {

	preview := map[string]any{
		"effect":     actionTypeLabel(actionType),
		"reversible": isReversible(actionType),
	}
	switch actionType {
	case "create_task":
		preview["task"] = map[string]any{
			"title": strings.TrimSpace(p.TaskTitle), "detail": strings.TrimSpace(p.TaskDetail),
			"priority": orElse(p.Priority, "normal"),
		}
		preview["summary"] = "An internal follow-up task will be created. It can be cancelled (rolled back) after creation."
	case "draft_email", "draft_notification":
		to := destinationLabel(dest)
		preview["to"] = to
		preview["subject"] = strings.TrimSpace(p.Subject)
		preview["body_preview"] = truncateText(p.Body, 400)
		preview["delivery"] = "Delivery is logged as intent (transport deferred). Not reversible once sent."
		preview["summary"] = fmt.Sprintf("A message will be delivered to %s.", to)
	case "push_summary":
		to := destinationLabel(dest)
		latest, err := s.store.LatestWeeklySummary(ctx, orgID, actorUserID)
		if err != nil {
			preview["error"] = "No weekly summary is available to push."
		} else {
			preview["headline"] = latest.Headline
			preview["period"] = fmt.Sprintf("%s – %s", latest.PeriodStart.Format("Jan 2"), latest.PeriodEnd.Format("Jan 2, 2006"))
			preview["summary"] = fmt.Sprintf("The latest AI weekly summary will be pushed to %s.", to)
		}
		preview["delivery"] = "Delivery is logged as intent (transport deferred)."
	case "push_metric":
		to := destinationLabel(dest)
		if p.MetricID == "" {
			preview["error"] = "No metric selected."
			break
		}
		reading, err := s.resolveMetric(ctx, orgID, actorUserID, p.MetricID, semantic.Request{})
		if err != nil {
			preview["error"] = "Could not resolve the metric: " + err.Error()
			break
		}
		preview["metric"] = reading.DisplayName
		preview["value"] = formatMetricValue(reading.Scalar, reading.Format, reading.Unit)
		preview["sql"] = reading.SQL
		preview["summary"] = fmt.Sprintf("%s (%s) will be pushed to %s.", reading.DisplayName,
			formatMetricValue(reading.Scalar, reading.Format, reading.Unit), to)
		preview["delivery"] = "Delivery is logged as intent (transport deferred)."
	case "trigger_workflow":
		preview["summary"] = "A workflow-proposed action awaiting approval."
	}
	return preview
}

// executeAction carries out an approved action. It returns the final status
// (executed | failed), the result payload, and a rollback reference where the
// effect is reversible. Called only after a human has approved (spec §3.J, §10).
func (s *Server) executeAction(ctx context.Context, orgID, actorUserID string, a store.ActionRequest, correlationID string) (string, []byte, string) {
	var p actionPayload
	_ = json.Unmarshal(a.Payload, &p)

	switch a.ActionType {
	case "create_task":
		title := strings.TrimSpace(p.TaskTitle)
		if title == "" {
			title = a.Title
		}
		task, err := s.store.CreateTask(ctx, store.CreateTaskInput{
			OrgID: orgID, ActorUserID: actorUserID, Title: title, Detail: p.TaskDetail,
			Priority: orElse(p.Priority, "normal"), SourceType: a.SourceType, SourceRef: a.SourceRef,
			CorrelationID: correlationID,
		})
		if err != nil {
			return "failed", mustJSON(map[string]any{"ok": false, "message": err.Error()}), ""
		}
		return "executed", mustJSON(map[string]any{
			"ok": true, "task_id": task.ID, "message": "Follow-up task created.",
		}), task.ID

	case "draft_email", "draft_notification", "push_summary", "push_metric", "trigger_workflow":
		// Outward actions: delivery is recorded as logged intent (real transport is
		// a later hardening step, like Phase 8/10 email). The action is marked
		// executed so the audit trail reflects that the authorized action was
		// carried out as far as the system goes.
		to := ""
		if a.DestinationName != "" {
			to = a.DestinationName + " (" + a.DestinationKind + ")"
		}
		s.logger.InfoContext(ctx, "action: outward delivery logged (transport deferred)",
			"action_id", a.ID, "action_type", a.ActionType, "destination", to)
		return "executed", mustJSON(map[string]any{
			"ok": true, "delivered": false, "logged": true, "destination": to,
			"message": "Delivery recorded as intent (transport deferred).",
		}), ""
	}
	return "failed", mustJSON(map[string]any{"ok": false, "message": "unknown action type"}), ""
}

// --- Workflow evaluation -------------------------------------------------

// evaluateWorkflow checks a workflow's condition and, when it holds, queues a
// pending action request (never executes it). Idempotent per period via the
// unique (workflow_id, period_key) index. Returns whether it fired.
func (s *Server) evaluateWorkflow(ctx context.Context, orgID, actorUserID string, wf store.Workflow, correlationID string) (bool, error) {
	periodKey := workflowPeriodKey(wf.Cadence, time.Now().UTC())
	fired := false
	reason := ""

	switch wf.TriggerType {
	case "metric_threshold":
		if wf.MetricID == "" {
			return false, nil
		}
		reading, err := s.resolveMetric(ctx, orgID, actorUserID, wf.MetricID, semantic.Request{})
		if err != nil || reading.Scalar == nil {
			return false, err
		}
		if breaches(*reading.Scalar, wf.Threshold, wf.Comparison) {
			fired = true
			reason = fmt.Sprintf("%s is %s (%s %g)", reading.DisplayName,
				formatMetricValue(reading.Scalar, reading.Format, reading.Unit),
				comparisonPhrase(wf.Comparison), wf.Threshold)
		}
	case "insight":
		if wf.MetricID == "" {
			return false, nil
		}
		open, _ := s.store.ListInsights(ctx, orgID, actorUserID, "open", 200)
		for _, in := range open {
			if in.MetricID == wf.MetricID && severityAtLeast(in.Severity, wf.MinSeverity) {
				fired = true
				reason = fmt.Sprintf("Open %s signal on %s: %s", in.Severity, orElse(in.MetricName, wf.MetricName), in.Headline)
				break
			}
		}
	}

	next := nextWorkflowRun(wf.Cadence, time.Now().UTC())
	if !fired {
		_ = s.store.MarkWorkflowEvaluated(ctx, orgID, actorUserID, wf.ID, false, next)
		return false, nil
	}

	// Build the proposed action's payload, carrying the period key for idempotency.
	var ap actionPayload
	_ = json.Unmarshal(wf.ActionPayload, &ap)
	ap.PeriodKey = periodKey
	if ap.TaskTitle == "" && wf.ActionType == "create_task" {
		ap.TaskTitle = wf.Name
	}
	if ap.TaskDetail == "" {
		ap.TaskDetail = reason
	}
	if ap.Subject == "" {
		ap.Subject = wf.Name
	}
	if ap.Body == "" {
		ap.Body = reason
	}
	payloadBytes := mustJSON(ap)

	var dest *store.ActionDestination
	if wf.DestinationID != "" {
		if d, err := s.store.ListDestinations(ctx, orgID, actorUserID); err == nil {
			for i := range d {
				if d[i].ID == wf.DestinationID {
					dest = &d[i]
				}
			}
		}
	}
	preview := s.buildActionPreview(ctx, orgID, actorUserID, wf.ActionType, ap, dest)

	_, err := s.store.CreateAction(ctx, store.CreateActionInput{
		OrgID: orgID, ActorUserID: actorUserID, ActionType: wf.ActionType,
		Title:  fmt.Sprintf("%s — %s", wf.Name, actionTypeLabel(wf.ActionType)),
		Detail: reason, DestinationID: wf.DestinationID, Payload: payloadBytes, Preview: mustJSON(preview),
		RequiresApproval: true, SourceType: "workflow", SourceRef: wf.Name, WorkflowID: wf.ID,
		Status: "pending", CorrelationID: correlationID,
	})
	if err != nil && err != store.ErrConflict {
		_ = s.store.MarkWorkflowEvaluated(ctx, orgID, actorUserID, wf.ID, false, next)
		return false, err
	}
	// Conflict means it already fired this period — treat as (idempotently) fired.
	_ = s.store.MarkWorkflowEvaluated(ctx, orgID, actorUserID, wf.ID, true, next)
	return true, nil
}

// --- helpers --------------------------------------------------------------

func destinationLabel(d *store.ActionDestination) string {
	if d == nil {
		return "the configured destination"
	}
	return fmt.Sprintf("%s (%s)", d.Name, d.Kind)
}

func severityRank(sev string) int {
	switch sev {
	case "info":
		return 1
	case "warning":
		return 2
	case "critical":
		return 3
	}
	return 0
}

func severityAtLeast(sev, min string) bool { return severityRank(sev) >= severityRank(min) }

func comparisonPhrase(op string) string {
	switch op {
	case "gt":
		return "greater than"
	case "gte":
		return "at or above"
	case "lt":
		return "less than"
	case "lte":
		return "at or below"
	case "eq":
		return "equal to"
	case "neq":
		return "not equal to"
	}
	return op
}

// workflowPeriodKey is the idempotency key for a workflow firing in a period.
func workflowPeriodKey(cadence string, now time.Time) string {
	switch cadence {
	case "hourly":
		return now.Format("2006-01-02T15")
	case "weekly":
		y, wk := now.ISOWeek()
		return fmt.Sprintf("%04d-W%02d", y, wk)
	default: // daily
		return now.Format("2006-01-02")
	}
}

func nextWorkflowRun(cadence string, now time.Time) *time.Time {
	var t time.Time
	switch cadence {
	case "hourly":
		t = now.Add(time.Hour)
	case "weekly":
		t = now.Add(7 * 24 * time.Hour)
	default: // daily
		t = now.Add(24 * time.Hour)
	}
	return &t
}

func orElse(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func truncateText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}
