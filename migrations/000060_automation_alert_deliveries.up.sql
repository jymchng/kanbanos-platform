-- One row per alert, channel and recipient that the worker has to send, a
-- queue like email_deliveries and webhook_deliveries. For the webhook channel
-- recipient is empty. A row whose sending failed is tried again; quiet hours
-- and a mute only postpone it. The id is also that of the notification or
-- email it becomes, and the event_id of its webhook deliveries.
CREATE TABLE IF NOT EXISTS automation_alert_deliveries (
    id              UUID PRIMARY KEY,
    tenant_id       UUID NOT NULL,
    automation_id   UUID NOT NULL REFERENCES automation_definitions(id) ON DELETE CASCADE,
    run_id          UUID,
    channel         TEXT NOT NULL, -- in_app | email | webhook
    recipient       TEXT NOT NULL DEFAULT '',
    alert           JSONB NOT NULL,
    status          TEXT NOT NULL DEFAULT 'pending', -- pending | retrying | delivering | delivered | dead_letter
    attempts        INTEGER NOT NULL DEFAULT 0,
    max_attempts    INTEGER NOT NULL DEFAULT 8,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS automation_alert_deliveries_due_idx
    ON automation_alert_deliveries (next_attempt_at)
    WHERE status IN ('pending', 'retrying', 'delivering');

-- The run history looks up the alerts of the runs on a page.
CREATE INDEX IF NOT EXISTS automation_alert_deliveries_run_idx
    ON automation_alert_deliveries (run_id);
CREATE INDEX IF NOT EXISTS webhook_deliveries_given_up_idx
    ON webhook_deliveries (event_id) WHERE status = 'dead_letter';
