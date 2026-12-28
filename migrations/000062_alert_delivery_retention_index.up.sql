-- The worker deletes finished alert deliveries by age. For a finished row
-- next_attempt_at is when it finished. email_deliveries and webhook_deliveries
-- have this index already.
CREATE INDEX IF NOT EXISTS automation_alert_deliveries_finished_idx
    ON automation_alert_deliveries (status, next_attempt_at);
