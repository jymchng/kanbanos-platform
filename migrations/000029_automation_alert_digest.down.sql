ALTER TABLE automation_alert_state
    DROP COLUMN IF EXISTS pending_alerts,
    DROP COLUMN IF EXISTS last_digest_at,
    DROP COLUMN IF EXISTS escalated_at;
