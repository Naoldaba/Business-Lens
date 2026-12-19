# workers

Go background jobs: data ingestion, scheduled syncs, alert evaluation, and
(later) agent runs. Phase 0 is a placeholder; the first real jobs arrive with
scheduled KPI alerts in Phase 8.

Jobs must be idempotent, retryable, and observable (spec §9).
