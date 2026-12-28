-- What the analytics report needs of a card's events, already replayed (card
-- #486). On a large tenant a report had to read, sort and replay every event
-- the tenant ever had. domain_events stays the source: refresh_card_flow
-- derives both tables from it and can be run again for any card.

-- One row for each event that changed a card's state.
CREATE TABLE IF NOT EXISTS card_state_changes (
    task_id    UUID        NOT NULL,
    event_seq  BIGINT      NOT NULL,
    tenant_id  UUID        NOT NULL,
    changed_at TIMESTAMPTZ NOT NULL,
    from_state TEXT, -- NULL: the card was created
    to_state   TEXT        NOT NULL,
    PRIMARY KEY (task_id, event_seq)
);

-- One row for each time a card was completed.
CREATE TABLE IF NOT EXISTS card_completions (
    task_id      UUID        NOT NULL,
    event_seq    BIGINT      NOT NULL,
    tenant_id    UUID        NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL,
    started_at   TIMESTAMPTZ, -- first change of state or claim, even one after the completion
    completed_at TIMESTAMPTZ NOT NULL,
    ended_at     TIMESTAMPTZ, -- when it was reopened or completed again
    PRIMARY KEY (task_id, event_seq)
);

-- Replays the events of these cards in the order in which they happened and
-- writes only the rows that differ. Events before a card's creation do not count.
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
                           WHEN 'task.completed' THEN NULLIF(e.payload->>'state_key', '') END AS state,
               count(*) FILTER (WHERE e.type = 'task.created') OVER card AS created
        FROM domain_events e
        WHERE e.tenant_id = ANY (tenants) AND e.aggregate_type = 'task' AND e.aggregate_id = ANY (ids)
          AND e.type IN ('task.created', 'task.transitioned', 'task.claimed', 'task.completed', 'task.reopened')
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

-- Every new event brings its card up to date in the same transaction, whoever
-- writes it. The lock makes two transactions that write events of one card wait
-- for each other, so that the later one replays both. The services have changed,
-- and so locked, the card before they publish.
CREATE OR REPLACE FUNCTION track_card_flow() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    cards UUID[];
BEGIN
    cards := ARRAY(
        SELECT DISTINCT aggregate_id::uuid FROM (
            SELECT CASE WHEN aggregate_id ~ '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$' THEN aggregate_id END AS aggregate_id
            FROM new_events
            WHERE aggregate_type = 'task'
              AND type IN ('task.created', 'task.transitioned', 'task.claimed', 'task.completed', 'task.reopened')) e
        WHERE aggregate_id IS NOT NULL);
    IF cards = '{}' THEN
        RETURN NULL;
    END IF;
    cards := ARRAY(SELECT id FROM tasks WHERE id = ANY (cards) ORDER BY id FOR NO KEY UPDATE);
    PERFORM refresh_card_flow(cards);
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS domain_events_card_flow ON domain_events;
CREATE TRIGGER domain_events_card_flow AFTER INSERT ON domain_events
    REFERENCING NEW TABLE AS new_events FOR EACH STATEMENT EXECUTE FUNCTION track_card_flow();

-- The past, in one call: that reads the events once instead of card by card. The
-- trigger above already holds new events back until this commits.
SELECT refresh_card_flow(ARRAY(SELECT id FROM tasks));

-- After the fill, which they would slow down. The figures of a deleted card go with it.
ALTER TABLE card_state_changes DROP CONSTRAINT IF EXISTS card_state_changes_task_id_fkey,
    ADD CONSTRAINT card_state_changes_task_id_fkey FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE;
ALTER TABLE card_completions DROP CONSTRAINT IF EXISTS card_completions_task_id_fkey,
    ADD CONSTRAINT card_completions_task_id_fkey FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE;
CREATE INDEX IF NOT EXISTS card_state_changes_tenant_idx
    ON card_state_changes(tenant_id, changed_at) INCLUDE (from_state, to_state);
CREATE INDEX IF NOT EXISTS card_completions_tenant_idx ON card_completions(tenant_id, completed_at);
-- Without this the planner takes every change for a day of its own, and sorts them all.
CREATE STATISTICS IF NOT EXISTS card_state_changes_day_stats
    ON ((changed_at AT TIME ZONE 'UTC')::date) FROM card_state_changes;
ANALYZE card_state_changes, card_completions;
