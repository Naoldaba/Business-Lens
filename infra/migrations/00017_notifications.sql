-- +goose Up
-- Phases 16 & 17: notification delivery.
--
-- Scheduled report delivery and alert notifications reuse the Phase 15
-- transactional outbox, so the outbox's template CHECK must admit the two new
-- template names. Alerts also gain an optional org-wide Slack/Teams incoming
-- webhook, stored on the organization.

ALTER TABLE email_outbox DROP CONSTRAINT email_outbox_template_check;
ALTER TABLE email_outbox ADD CONSTRAINT email_outbox_template_check
    CHECK (template IN ('invitation', 'password_reset', 'email_verification',
                        'report_ready', 'alert_fired'));

-- Slack/Teams-compatible incoming webhook for alert breaches; '' means none.
ALTER TABLE organizations
    ADD COLUMN alert_webhook_url TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE organizations DROP COLUMN alert_webhook_url;

ALTER TABLE email_outbox DROP CONSTRAINT email_outbox_template_check;
ALTER TABLE email_outbox ADD CONSTRAINT email_outbox_template_check
    CHECK (template IN ('invitation', 'password_reset', 'email_verification'));
