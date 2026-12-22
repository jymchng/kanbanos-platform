BEGIN;

DROP INDEX IF EXISTS agent_event_subscriptions_push_idx;
ALTER TABLE agent_event_subscriptions
    DROP COLUMN IF EXISTS delivery_type,
    DROP COLUMN IF EXISTS delivery_path,
    DROP COLUMN IF EXISTS delivery_generation,
    DROP COLUMN IF EXISTS delivery_since,
    DROP COLUMN IF EXISTS delivery_state,
    DROP COLUMN IF EXISTS delivery_connected_at,
    DROP COLUMN IF EXISTS delivery_error,
    DROP COLUMN IF EXISTS delivery_failures,
    DROP COLUMN IF EXISTS delivery_next_attempt_at,
    DROP COLUMN IF EXISTS delivery_lease_owner,
    DROP COLUMN IF EXISTS delivery_lease_until;

COMMIT;
