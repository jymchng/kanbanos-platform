-- 000009: webhook delivery (KOS-IMP-19) and the schema side of MCP push
-- (KOS-IMP-20). MCP notifications are transport-level and need no tables, so
-- this migration only extends the webhook integration surface.

-- The HMAC signing secret must be recoverable to sign payloads; the legacy
-- secret_hash column keeps its PBKDF2-style digest for compatibility. The
-- plaintext secret is returned exactly once at endpoint creation.
ALTER TABLE webhook_endpoints ADD COLUMN IF NOT EXISTS secret TEXT NOT NULL DEFAULT '';

-- One row per event x endpoint delivery: the outbox-shaped queue drained by
-- the worker, with retry/backoff state and the final response record.
CREATE TABLE IF NOT EXISTS webhook_deliveries (
    id              UUID PRIMARY KEY,
    tenant_id       UUID NOT NULL,
    endpoint_id     UUID NOT NULL REFERENCES webhook_endpoints(id) ON DELETE CASCADE,
    event_id        TEXT NOT NULL DEFAULT '',
    event_type      TEXT NOT NULL,
    payload         JSONB NOT NULL DEFAULT '{}'::jsonb,
    status          TEXT NOT NULL DEFAULT 'pending',
    attempts        INTEGER NOT NULL DEFAULT 0,
    max_attempts    INTEGER NOT NULL DEFAULT 8,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_attempt_at TIMESTAMPTZ,
    response_status INTEGER NOT NULL DEFAULT 0,
    response_body   TEXT NOT NULL DEFAULT '',
    last_error      TEXT NOT NULL DEFAULT '',
    delivered_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS webhook_deliveries_due_idx
    ON webhook_deliveries(status, next_attempt_at);
CREATE INDEX IF NOT EXISTS webhook_deliveries_endpoint_idx
    ON webhook_deliveries(tenant_id, endpoint_id, created_at DESC);
CREATE INDEX IF NOT EXISTS webhook_deliveries_tenant_idx
    ON webhook_deliveries(tenant_id, created_at DESC);
