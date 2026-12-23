-- The digest flusher only looks at open alert states with batched notices,
-- ordered by updated_at. A partial index keeps that a targeted scan instead of
-- a sequential scan over every alert state.
CREATE INDEX IF NOT EXISTS automation_alert_state_pending_digest_idx
    ON automation_alert_state (updated_at)
    WHERE pending_alerts > 0 AND status = 'open';
