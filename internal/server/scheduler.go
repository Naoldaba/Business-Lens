package server

import (
	"context"
	"time"

	"github.com/business-lens/business-lens/internal/email"
)

// Phase 8: the in-process scheduler (docs/implementation_plan.md Phase 8; spec
// §9). It periodically evaluates due KPI alerts and generates weekly summaries.
// It is a goroutine inside the API process (the plan's "goroutines + a job
// library" option, kept simple for the MVP); set SCHEDULER_ENABLED=false to run
// the API without it when a dedicated worker owns scheduling.
//
// Evaluation is idempotent (one alert event per period, see store.RecordEvaluation)
// and observable (every breach and error is audited/logged), so a missed or
// duplicated tick never produces a duplicate alert.

// StartScheduler launches the background loop and returns immediately. It stops
// when ctx is cancelled (graceful shutdown).
func (s *Server) StartScheduler(ctx context.Context) {
	interval := s.cfg.SchedulerInterval
	if interval < 5*time.Second {
		interval = 60 * time.Second
	}
	s.logger.Info("alert scheduler started", "interval", interval.String())

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		// Run a sweep shortly after start so a freshly-created alert is evaluated
		// without waiting a full interval.
		first := time.NewTimer(3 * time.Second)
		defer first.Stop()

		var lastSummarySweep, lastInsightSweep time.Time
		for {
			select {
			case <-ctx.Done():
				s.logger.Info("alert scheduler stopped")
				return
			case <-first.C:
				s.runAlertSweep(ctx)
				s.runEmailOutbox(ctx)
			case <-ticker.C:
				s.runAlertSweep(ctx)
				s.runEmailOutbox(ctx)
				// Weekly-summary and insight generation are heavier; run hourly.
				if time.Since(lastSummarySweep) >= time.Hour {
					s.runSummarySweep(ctx)
					lastSummarySweep = time.Now()
				}
				if time.Since(lastInsightSweep) >= time.Hour {
					s.runInsightSweep(ctx)
					s.runReportSweep(ctx)
					s.runForecastSweep(ctx)
					s.runAgentSweep(ctx)
					s.runWorkflowSweep(ctx)
					s.runSourceSyncSweep(ctx)
					lastInsightSweep = time.Now()
				}
			}
		}
	}()
}

// runAlertSweep evaluates every due alert across tenants. Each alert is evaluated
// inside its own organization's scope, acting as the alert's creator.
func (s *Server) runAlertSweep(ctx context.Context) {
	due, err := s.store.DueAlerts(ctx, 200)
	if err != nil {
		s.logger.ErrorContext(ctx, "scheduler: list due alerts failed", "error", err)
		return
	}
	for _, d := range due {
		if ctx.Err() != nil {
			return
		}
		if d.ActorUserID == "" {
			// The creator was removed; we have no member to act as. Skip quietly —
			// an admin can re-create the alert. (Avoids a tight retry loop.)
			s.logger.WarnContext(ctx, "scheduler: alert has no actor, skipping", "alert_id", d.ID)
			continue
		}
		outcome := s.evaluateAlert(ctx, d)
		if outcome.err != nil {
			s.logger.WarnContext(ctx, "scheduler: alert evaluation failed",
				"alert_id", d.ID, "error", outcome.err)
		}
	}
	if len(due) > 0 {
		s.logger.InfoContext(ctx, "scheduler: alert sweep complete", "evaluated", len(due))
	}
}

// maxEmailAttempts bounds outbox retries before a row is marked permanently
// failed (one claim increments the count, so this caps total tries).
const maxEmailAttempts = 6

// runEmailOutbox drains the transactional email outbox (Phase 15): it claims a
// batch of due, pending emails, renders and sends each, and records the outcome.
// Claiming leases rows (pushes next_attempt_at out), so sending over the network
// never blocks another tick and a transient failure is retried with backoff.
func (s *Server) runEmailOutbox(ctx context.Context) {
	claimed, err := s.store.ClaimDueEmails(ctx, 20)
	if err != nil {
		s.logger.ErrorContext(ctx, "scheduler: claim outbox emails failed", "error", err)
		return
	}
	for _, c := range claimed {
		if ctx.Err() != nil {
			return
		}
		rendered, rerr := email.Render(c.Template, c.Payload)
		if rerr != nil {
			// A render error will not fix itself on retry: fail permanently.
			s.logger.ErrorContext(ctx, "scheduler: render email failed",
				"outbox_id", c.ID, "template", c.Template, "error", rerr)
			_ = s.store.MarkEmailFailed(ctx, c.ID, rerr.Error(), nil)
			continue
		}
		sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		serr := s.email.Send(sendCtx, email.Message{
			To: c.To, Subject: rendered.Subject, HTML: rendered.HTML, Text: rendered.Text,
		})
		cancel()
		if serr != nil {
			next := s.emailRetryAt(c.Attempts)
			if next == nil {
				s.logger.ErrorContext(ctx, "scheduler: email delivery failed permanently",
					"outbox_id", c.ID, "attempts", c.Attempts, "error", serr)
			} else {
				s.logger.WarnContext(ctx, "scheduler: email delivery failed, will retry",
					"outbox_id", c.ID, "attempts", c.Attempts, "error", serr)
			}
			_ = s.store.MarkEmailFailed(ctx, c.ID, serr.Error(), next)
			continue
		}
		if err := s.store.MarkEmailSent(ctx, c.ID); err != nil {
			s.logger.ErrorContext(ctx, "scheduler: mark email sent failed", "outbox_id", c.ID, "error", err)
		}
	}
	if len(claimed) > 0 {
		s.logger.InfoContext(ctx, "scheduler: email outbox drained", "claimed", len(claimed))
	}
}

// emailRetryAt returns the next attempt time for a failed send using capped
// exponential backoff, or nil when retries are exhausted.
func (s *Server) emailRetryAt(attempts int) *time.Time {
	if attempts >= maxEmailAttempts {
		return nil
	}
	backoff := time.Duration(1<<attempts) * time.Minute // 2,4,8,16,32,64 min
	if backoff > time.Hour {
		backoff = time.Hour
	}
	t := time.Now().Add(backoff)
	return &t
}

// runSummarySweep generates the latest weekly summary for each org that has alert
// subscriptions and is missing one for the current period. Generation is skipped
// when the summary already exists (idempotent).
func (s *Server) runSummarySweep(ctx context.Context) {
	orgs, err := s.store.SchedulableOrgs(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "scheduler: list orgs failed", "error", err)
		return
	}
	start, _ := lastCompleteWeek(time.Now().UTC())
	for _, o := range orgs {
		if ctx.Err() != nil {
			return
		}
		exists, err := s.store.WeeklySummaryExists(ctx, o.OrgID, o.ActorUserID, start)
		if err != nil || exists {
			continue
		}
		if _, err := s.buildWeeklySummary(ctx, o.OrgID, o.ActorUserID, ""); err != nil {
			s.logger.WarnContext(ctx, "scheduler: weekly summary failed", "org", o.OrgID, "error", err)
		}
	}
}

// runInsightSweep generates automated insights for each org that has published
// metrics (Phase 9). Generation is idempotent, so re-running never duplicates a
// signal, and a missing AI service simply skips the sweep.
func (s *Server) runInsightSweep(ctx context.Context) {
	if s.ai == nil {
		return
	}
	orgs, err := s.store.OrgsWithPublishedMetrics(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "scheduler: list orgs for insights failed", "error", err)
		return
	}
	for _, o := range orgs {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.generateInsights(ctx, o.OrgID, o.ActorUserID, ""); err != nil {
			s.logger.WarnContext(ctx, "scheduler: insight generation failed", "org", o.OrgID, "error", err)
		}
	}
}

// runReportSweep generates every scheduled report that is due, across tenants, each
// inside its own organization's scope (Phase 10). Generation is idempotent per
// period, so a retried tick never produces a duplicate run.
func (s *Server) runReportSweep(ctx context.Context) {
	due, err := s.store.DueReports(ctx, 200)
	if err != nil {
		s.logger.ErrorContext(ctx, "scheduler: list due reports failed", "error", err)
		return
	}
	for _, d := range due {
		if ctx.Err() != nil {
			return
		}
		if _, _, err := s.generateReport(ctx, d.OrgID, d.ActorUserID, d.ID, false, ""); err != nil {
			s.logger.WarnContext(ctx, "scheduler: report generation failed", "report", d.ID, "error", err)
		}
	}
}

// runForecastSweep refreshes every scheduled forecast that is due, across tenants,
// each inside its own organization's scope (Phase 11). Snapshots are idempotent per
// period, so a retried tick never produces a duplicate run, and a missing AI service
// simply skips the sweep.
func (s *Server) runForecastSweep(ctx context.Context) {
	if s.ai == nil {
		return
	}
	due, err := s.store.DueForecasts(ctx, 200)
	if err != nil {
		s.logger.ErrorContext(ctx, "scheduler: list due forecasts failed", "error", err)
		return
	}
	for _, d := range due {
		if ctx.Err() != nil {
			return
		}
		if _, _, err := s.generateForecastRun(ctx, d.OrgID, d.ActorUserID, d.ID, false, ""); err != nil {
			s.logger.WarnContext(ctx, "scheduler: forecast generation failed", "forecast", d.ID, "error", err)
		}
	}
}

// runWorkflowSweep evaluates every due workflow across tenants, each inside its own
// organization's scope (Phase 13). A workflow that meets its condition QUEUES a
// pending action request — it never executes an action itself; the human approval
// gate always applies. Firing is idempotent per period, so a retried tick never
// double-queues an action.
func (s *Server) runWorkflowSweep(ctx context.Context) {
	due, err := s.store.DueWorkflows(ctx, 200)
	if err != nil {
		s.logger.ErrorContext(ctx, "scheduler: list due workflows failed", "error", err)
		return
	}
	for _, d := range due {
		if ctx.Err() != nil {
			return
		}
		wf, err := s.store.WorkflowByID(ctx, d.OrgID, d.ActorUserID, d.ID)
		if err != nil {
			s.logger.WarnContext(ctx, "scheduler: load workflow failed", "workflow", d.ID, "error", err)
			continue
		}
		if _, err := s.evaluateWorkflow(ctx, d.OrgID, d.ActorUserID, wf, ""); err != nil {
			s.logger.WarnContext(ctx, "scheduler: workflow evaluation failed", "workflow", d.ID, "error", err)
		}
	}
}

// runSourceSyncSweep re-syncs every data source whose scheduled sync is due, across
// tenants, each inside its own organization's scope (Phase 14). Each sync is recorded
// in source_syncs for the catalog's sync history.
func (s *Server) runSourceSyncSweep(ctx context.Context) {
	due, err := s.store.DueSourceSyncs(ctx, 200)
	if err != nil {
		s.logger.ErrorContext(ctx, "scheduler: list due source syncs failed", "error", err)
		return
	}
	for _, d := range due {
		if ctx.Err() != nil {
			return
		}
		if err := s.runScheduledSourceSync(ctx, d); err != nil {
			s.logger.WarnContext(ctx, "scheduler: source sync failed", "source", d.ID, "error", err)
		}
	}
}

// runAgentSweep runs every scheduled agent that is due, across tenants, each inside
// its own organization's scope (Phase 12). Each run is bounded and read-only, and any
// consequential action it proposes is queued as a pending approval — never executed.
func (s *Server) runAgentSweep(ctx context.Context) {
	due, err := s.store.DueAgents(ctx, 200)
	if err != nil {
		s.logger.ErrorContext(ctx, "scheduler: list due agents failed", "error", err)
		return
	}
	for _, d := range due {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.runAgent(ctx, d.OrgID, d.ActorUserID, d.ID, "scheduled", ""); err != nil {
			s.logger.WarnContext(ctx, "scheduler: agent run failed", "agent", d.ID, "error", err)
		}
	}
}
