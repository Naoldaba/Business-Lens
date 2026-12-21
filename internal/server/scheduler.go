package server

import (
	"context"
	"time"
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

		var lastSummarySweep time.Time
		for {
			select {
			case <-ctx.Done():
				s.logger.Info("alert scheduler stopped")
				return
			case <-first.C:
				s.runAlertSweep(ctx)
			case <-ticker.C:
				s.runAlertSweep(ctx)
				// Weekly-summary generation is heavier; run it at most hourly.
				if time.Since(lastSummarySweep) >= time.Hour {
					s.runSummarySweep(ctx)
					lastSummarySweep = time.Now()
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
