DROP INDEX IF EXISTS automation_alert_history_idx;
DROP TABLE IF EXISTS automation_alert_history;

ALTER TABLE automation_alert_state
    DROP COLUMN IF EXISTS muted_until,
    DROP COLUMN IF EXISTS mute_reason;
