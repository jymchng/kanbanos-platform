-- Digest batching, escalation state and quiet-hours bookkeeping.
ALTER TABLE automation_alert_state
    ADD COLUMN IF NOT EXISTS pending_alerts INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS last_digest_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS escalated_at TIMESTAMPTZ;
