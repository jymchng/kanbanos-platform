-- KOS-IMP-35: durable email notification deliveries.
--
-- The email channel was modelled (preferences, rules) but never dispatched.
-- One row is queued per routed notification, rendered once, then sent by the
-- worker with retries and exponential backoff. Rows are kept after delivery
-- or dead-lettering as an audit record (recipient-scoped read API).

CREATE TABLE IF NOT EXISTS email_deliveries (
    id              UUID PRIMARY KEY,
    tenant_id       UUID NOT NULL,
    recipient_id    UUID NOT NULL,
    to_address      TEXT NOT NULL,
    event_type      TEXT NOT NULL,
    subject         TEXT NOT NULL,
    text_body       TEXT NOT NULL DEFAULT '',
    html_body       TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'pending',
    attempts        INTEGER NOT NULL DEFAULT 0,
    max_attempts    INTEGER NOT NULL DEFAULT 5,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_attempt_at TIMESTAMPTZ,
    last_error      TEXT NOT NULL DEFAULT '',
    delivered_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS email_deliveries_due_idx
    ON email_deliveries(status, next_attempt_at);
CREATE INDEX IF NOT EXISTS email_deliveries_recipient_idx
    ON email_deliveries(tenant_id, recipient_id, created_at DESC);
