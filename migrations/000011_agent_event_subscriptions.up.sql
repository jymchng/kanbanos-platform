-- KOS-IMP-28: agent-subscribable events.
--
-- Subscriptions are identity-scoped filters over the domain event outbox.
-- Deliveries persist the fanned-out events so subscribers can replay from a
-- cursor, acknowledge what they processed, and reconnect without gaps.
-- Retention is bounded by the worker (time window + per-subscription cap).

BEGIN;

CREATE TABLE IF NOT EXISTS agent_event_subscriptions (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    identity_id UUID NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    name        TEXT NOT NULL DEFAULT '',
    -- Array of event-type filters; empty means all events. Supports exact
    -- names, "prefix.*" wildcards and documented aliases (board.activity).
    event_types JSONB NOT NULL DEFAULT '[]'::jsonb,
    board_id    UUID,
    task_id     UUID,
    -- Last acknowledged event sequence; the replay position.
    cursor      BIGINT NOT NULL DEFAULT 0,
    status      TEXT NOT NULL DEFAULT 'active',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at  TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS agent_event_subscriptions_identity_idx
    ON agent_event_subscriptions(tenant_id, identity_id, created_at DESC);
CREATE INDEX IF NOT EXISTS agent_event_subscriptions_active_idx
    ON agent_event_subscriptions(tenant_id, status) WHERE status = 'active';
CREATE INDEX IF NOT EXISTS agent_event_subscriptions_expiry_idx
    ON agent_event_subscriptions(expires_at) WHERE expires_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS agent_event_deliveries (
    id              UUID PRIMARY KEY,
    subscription_id UUID NOT NULL REFERENCES agent_event_subscriptions(id) ON DELETE CASCADE,
    tenant_id       UUID NOT NULL,
    event_seq       BIGINT NOT NULL,
    event_id        UUID NOT NULL,
    event_type      TEXT NOT NULL,
    aggregate_type  TEXT NOT NULL DEFAULT '',
    aggregate_id    TEXT NOT NULL DEFAULT '',
    actor_type      TEXT NOT NULL DEFAULT '',
    actor_id        TEXT NOT NULL DEFAULT '',
    payload         JSONB NOT NULL DEFAULT '{}'::jsonb,
    occurred_at     TIMESTAMPTZ NOT NULL,
    delivered_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    acked_at        TIMESTAMPTZ
);

-- One delivery per (subscription, event): fan-out is idempotent across
-- consumer retries.
CREATE UNIQUE INDEX IF NOT EXISTS agent_event_deliveries_sub_event_idx
    ON agent_event_deliveries(subscription_id, event_seq);
CREATE INDEX IF NOT EXISTS agent_event_deliveries_replay_idx
    ON agent_event_deliveries(tenant_id, subscription_id, event_seq);
CREATE INDEX IF NOT EXISTS agent_event_deliveries_unacked_idx
    ON agent_event_deliveries(subscription_id) WHERE acked_at IS NULL;
CREATE INDEX IF NOT EXISTS agent_event_deliveries_retention_idx
    ON agent_event_deliveries(delivered_at);

COMMIT;
