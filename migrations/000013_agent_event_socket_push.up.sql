-- KOS-IMP-38: push deliveries to an agent's Unix domain socket.
--
-- A subscription optionally names a socket. The worker holding the lease
-- connects to it and pushes unacknowledged deliveries. The handshake secret is
-- derived from AUTH_SECRET and delivery_generation, so it is not stored.

BEGIN;

ALTER TABLE agent_event_subscriptions
    ADD COLUMN IF NOT EXISTS delivery_type            TEXT CHECK (delivery_type IN ('uds')),
    ADD COLUMN IF NOT EXISTS delivery_path            TEXT,
    -- Changes whenever the target is set or removed; an older connection stops.
    ADD COLUMN IF NOT EXISTS delivery_generation      BIGINT NOT NULL DEFAULT 0,
    -- Deliveries fanned out since then are pushed even below the cursor: an
    -- event can commit after a later one was acknowledged.
    ADD COLUMN IF NOT EXISTS delivery_since           TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS delivery_state           TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS delivery_connected_at    TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS delivery_error           TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS delivery_failures        INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS delivery_next_attempt_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS delivery_lease_owner     UUID,
    ADD COLUMN IF NOT EXISTS delivery_lease_until     TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS agent_event_subscriptions_push_idx
    ON agent_event_subscriptions(delivery_next_attempt_at) WHERE delivery_type IS NOT NULL;

COMMIT;
