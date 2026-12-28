-- The flow report follows a card that is cancelled, restored, reopened or put
-- back to an earlier state (card #490). Before, such a card stayed in its old
-- state until its next transition.
--
-- A cancelled card counts in the cancelled state of its workflow. If the
-- workflow has none, cancelling archives the card, and it leaves the flow: its
-- to_state is ''. The way back has the from_state ''. None of these events
-- starts or completes a card, so lead and cycle times of other cards stay.
COMMENT ON COLUMN card_state_changes.to_state IS '"": the card left the flow, cancelled in a workflow without a cancelled state';

-- Events written until now are complete, and new ones wait for the new functions.
LOCK TABLE domain_events IN SHARE ROW EXCLUSIVE MODE;

CREATE OR REPLACE FUNCTION refresh_card_flow(cards UUID[]) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    -- Looked up as arrays and not joined: without statistics, as during an
    -- import, a join would compare every event with every card.
    ids     TEXT[] := cards::text[];
    tenants UUID[] := ARRAY(SELECT DISTINCT tenant_id FROM tasks WHERE id = ANY (cards));
BEGIN
    WITH events AS MATERIALIZED (
        SELECT e.tenant_id, e.aggregate_id::uuid AS task_id, e.seq, e.type, e.occurred_at,
               CASE e.type WHEN 'task.created' THEN COALESCE(NULLIF(e.payload->>'state_key', ''), 'backlog')
                           WHEN 'task.transitioned' THEN NULLIF(e.payload->>'to_state', '')
                           WHEN 'task.completed' THEN NULLIF(e.payload->>'state_key', '')
                           WHEN 'task.cancelled' THEN CASE WHEN e.payload->>'archived' = 'true' THEN '' ELSE NULLIF(e.payload->>'to_state', '') END
                           WHEN 'task.restored' THEN NULLIF(e.payload->>'to_state', '')
                           WHEN 'task.reopened' THEN NULLIF(e.payload->>'to_state', '')
                           WHEN 'task.reverted' THEN NULLIF(e.payload->>'to_state', '') END AS state,
               count(*) FILTER (WHERE e.type = 'task.created') OVER card AS created
        FROM domain_events e
        WHERE e.tenant_id = ANY (tenants) AND e.aggregate_type = 'task' AND e.aggregate_id = ANY (ids)
          AND e.type IN ('task.created', 'task.transitioned', 'task.claimed', 'task.completed', 'task.reopened',
                         'task.cancelled', 'task.restored', 'task.reverted')
        WINDOW card AS (PARTITION BY e.tenant_id, e.aggregate_id ORDER BY e.occurred_at, e.seq)
    ), steps AS (
        -- Rows without a state are in a part of their own, and so is a second
        -- creation, which counts as another card and leaves the state alone.
        SELECT *, CASE WHEN type <> 'task.created' THEN
                   lag(state) OVER (PARTITION BY tenant_id, task_id, state IS NULL, type = 'task.created' AND created > 1 ORDER BY occurred_at, seq)
               END AS from_state
        FROM events WHERE created > 0
    ), changes AS MATERIALIZED (
        SELECT * FROM steps WHERE state IS DISTINCT FROM from_state
    ), completions AS MATERIALIZED (
        SELECT * FROM (
            SELECT *, min(occurred_at) OVER card AS created_at,
                   min(occurred_at) FILTER (WHERE type = 'task.claimed' OR (type = 'task.transitioned' AND state <> from_state)) OVER (PARTITION BY tenant_id, task_id) AS started_at,
                   lead(occurred_at) OVER (PARTITION BY tenant_id, task_id, type IN ('task.completed', 'task.reopened') ORDER BY occurred_at, seq) AS ended_at
            FROM steps
            WINDOW card AS (PARTITION BY tenant_id, task_id ORDER BY occurred_at, seq)) timed
        WHERE type = 'task.completed'
    ), gone_changes AS (
        DELETE FROM card_state_changes d
        WHERE d.task_id = ANY (cards) AND d.event_seq NOT IN (SELECT seq FROM changes)
    ), gone_completions AS (
        DELETE FROM card_completions d
        WHERE d.task_id = ANY (cards) AND d.event_seq NOT IN (SELECT seq FROM completions)
    ), new_changes AS (
        INSERT INTO card_state_changes AS old (task_id, event_seq, tenant_id, changed_at, from_state, to_state)
        SELECT task_id, seq, tenant_id, occurred_at, from_state, state FROM changes ORDER BY seq
        ON CONFLICT (task_id, event_seq) DO UPDATE
        SET tenant_id = EXCLUDED.tenant_id, changed_at = EXCLUDED.changed_at, from_state = EXCLUDED.from_state, to_state = EXCLUDED.to_state
        WHERE (old.tenant_id, old.changed_at, old.from_state, old.to_state)
              IS DISTINCT FROM (EXCLUDED.tenant_id, EXCLUDED.changed_at, EXCLUDED.from_state, EXCLUDED.to_state)
    )
    INSERT INTO card_completions AS old (task_id, event_seq, tenant_id, created_at, started_at, completed_at, ended_at)
    SELECT task_id, seq, tenant_id, created_at, started_at, occurred_at, ended_at FROM completions ORDER BY seq
    ON CONFLICT (task_id, event_seq) DO UPDATE
    SET tenant_id = EXCLUDED.tenant_id, created_at = EXCLUDED.created_at, started_at = EXCLUDED.started_at,
        completed_at = EXCLUDED.completed_at, ended_at = EXCLUDED.ended_at
    WHERE (old.tenant_id, old.created_at, old.started_at, old.completed_at, old.ended_at)
          IS DISTINCT FROM (EXCLUDED.tenant_id, EXCLUDED.created_at, EXCLUDED.started_at, EXCLUDED.completed_at, EXCLUDED.ended_at);
END $$;

CREATE OR REPLACE FUNCTION track_card_flow() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    cards UUID[];
BEGIN
    cards := ARRAY(
        SELECT DISTINCT aggregate_id::uuid FROM (
            SELECT CASE WHEN aggregate_id ~ '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$' THEN aggregate_id END AS aggregate_id
            FROM new_events
            WHERE aggregate_type = 'task'
              AND type IN ('task.created', 'task.transitioned', 'task.claimed', 'task.completed', 'task.reopened',
                         'task.cancelled', 'task.restored', 'task.reverted')) e
        WHERE aggregate_id IS NOT NULL);
    IF cards = '{}' THEN
        RETURN NULL;
    END IF;
    cards := ARRAY(SELECT id FROM tasks WHERE id = ANY (cards) ORDER BY id FOR NO KEY UPDATE);
    PERFORM refresh_card_flow(cards);
    RETURN NULL;
END $$;

-- Only cards with such events change.
SELECT refresh_card_flow(ARRAY(
    SELECT DISTINCT t.id FROM domain_events e
    JOIN tasks t ON t.tenant_id = e.tenant_id AND t.id::text = e.aggregate_id
    WHERE e.aggregate_type = 'task'
      AND e.type IN ('task.cancelled', 'task.restored', 'task.reopened', 'task.reverted')));
ANALYZE card_state_changes, card_completions;
