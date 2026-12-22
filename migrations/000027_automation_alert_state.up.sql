-- One alert state per automation: consecutive failures drive the threshold,
-- last_notified_at enforces the cooldown, and status open -> resolved records
-- recovery so the resolved notice is sent exactly once.
CREATE TABLE IF NOT EXISTS automation_alert_state (
    id                   UUID PRIMARY KEY,
    tenant_id            UUID NOT NULL,
    automation_id        UUID NOT NULL REFERENCES automation_definitions(id) ON DELETE CASCADE,
    status               TEXT NOT NULL DEFAULT 'open', -- open | resolved
    consecutive_failures INT NOT NULL DEFAULT 0,
    last_run_id          UUID,
    opened_at            TIMESTAMPTZ,
    last_notified_at     TIMESTAMPTZ,
    resolved_at          TIMESTAMPTZ,
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (automation_id)
);

CREATE INDEX IF NOT EXISTS automation_alert_state_tenant_idx
    ON automation_alert_state (tenant_id, status, updated_at DESC);
