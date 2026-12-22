-- Alert delivery history plus per-automation mute/snooze. A muted automation
-- still updates its alert state (open/resolved, consecutive failures); the
-- history row records that the send was suppressed.
ALTER TABLE automation_alert_state
    ADD COLUMN IF NOT EXISTS muted_until TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS mute_reason TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS automation_alert_history (
    id            UUID PRIMARY KEY,
    tenant_id     UUID NOT NULL,
    automation_id UUID NOT NULL REFERENCES automation_definitions(id) ON DELETE CASCADE,
    run_id        UUID,
    kind          TEXT NOT NULL, -- failed | resolved | test
    channels      TEXT[] NOT NULL DEFAULT '{}',
    recipients    TEXT[] NOT NULL DEFAULT '{}',
    suppressed    BOOLEAN NOT NULL DEFAULT FALSE,
    detail        TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS automation_alert_history_idx
    ON automation_alert_history (tenant_id, automation_id, created_at DESC);
