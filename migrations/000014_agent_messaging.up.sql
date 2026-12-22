-- KOS-IMP-36: agent endpoint registry and agent-to-agent messaging.
--
-- Addresses and message bodies are data for the agents. The platform never
-- opens a published address, and bodies are never copied to domain_events,
-- audit_events or mcp_tool_invocations.

-- Where an identity can be reached. A row is live until its lease expires.
CREATE TABLE IF NOT EXISTS agent_endpoints (
    id            UUID PRIMARY KEY,
    tenant_id     UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    identity_id   UUID NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    kind          TEXT NOT NULL CHECK (kind IN ('uds', 'relay')),
    address       TEXT NOT NULL DEFAULT '',
    host_id       TEXT NOT NULL,
    session_label TEXT NOT NULL DEFAULT '',
    capabilities  TEXT[] NOT NULL DEFAULT '{}',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    renewed_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at    TIMESTAMPTZ NOT NULL,
    UNIQUE (tenant_id, identity_id, kind, host_id, session_label)
);
CREATE INDEX IF NOT EXISTS agent_endpoints_live_idx ON agent_endpoints(tenant_id, expires_at);
CREATE INDEX IF NOT EXISTS agent_endpoints_host_idx ON agent_endpoints(tenant_id, host_id);
CREATE INDEX IF NOT EXISTS agent_endpoints_expiry_idx ON agent_endpoints(expires_at);

CREATE TABLE IF NOT EXISTS agent_topic_subscriptions (
    tenant_id   UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    topic       TEXT NOT NULL,
    identity_id UUID NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, topic, identity_id)
);
CREATE INDEX IF NOT EXISTS agent_topic_subscriptions_identity_idx
    ON agent_topic_subscriptions(tenant_id, identity_id);

-- Token bucket per sender. Its row lock also serializes one sender's sends.
CREATE TABLE IF NOT EXISTS agent_message_senders (
    tenant_id   UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    identity_id UUID NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    tokens      DOUBLE PRECISION NOT NULL,
    refilled_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, identity_id)
);

-- Sequence counter per recipient. Its row lock makes sequence order equal
-- commit order, so a reader's cursor can never pass an uncommitted message.
CREATE TABLE IF NOT EXISTS agent_mailboxes (
    tenant_id   UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    identity_id UUID NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    last_seq    BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (tenant_id, identity_id)
);

CREATE TABLE IF NOT EXISTS agent_messages (
    id              UUID PRIMARY KEY,
    tenant_id       UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    sender_id       UUID NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL CHECK (kind IN ('request', 'reply', 'event')),
    -- The endpoint may be gone before the message is read, so no foreign key.
    endpoint_id     UUID,
    topic           TEXT,
    reply_to        UUID,
    correlation_id  TEXT NOT NULL DEFAULT '',
    task_id         UUID REFERENCES tasks(id) ON DELETE SET NULL,
    -- json, not jsonb: the text is handed on as it was sent.
    body            JSON NOT NULL,
    idempotency_key TEXT,
    request_hash    TEXT NOT NULL,
    recipients      INT NOT NULL DEFAULT 0,
    skipped         INT NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL,
    expires_at      TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS agent_messages_idempotency_uq
    ON agent_messages(tenant_id, sender_id, idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS agent_messages_created_idx ON agent_messages(created_at);
CREATE INDEX IF NOT EXISTS agent_messages_task_idx ON agent_messages(task_id) WHERE task_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS agent_message_deliveries (
    message_id   UUID NOT NULL REFERENCES agent_messages(id) ON DELETE CASCADE,
    tenant_id    UUID NOT NULL,
    recipient_id UUID NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    seq          BIGINT NOT NULL,
    expires_at   TIMESTAMPTZ NOT NULL,
    acked_at     TIMESTAMPTZ,
    PRIMARY KEY (message_id, recipient_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS agent_message_deliveries_seq_uq
    ON agent_message_deliveries(tenant_id, recipient_id, seq);
CREATE INDEX IF NOT EXISTS agent_message_deliveries_pending_idx
    ON agent_message_deliveries(tenant_id, recipient_id, seq) WHERE acked_at IS NULL;
