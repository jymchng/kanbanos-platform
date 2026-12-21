---------------------------------------------------------------
-- KOS-IMP-06: threaded comments and resolution
---------------------------------------------------------------
ALTER TABLE task_comments
    ADD COLUMN IF NOT EXISTS resolved_at     TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS resolved_by     TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS resolution_note TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS task_comments_parent_idx
    ON task_comments(parent_id) WHERE parent_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS task_comments_unresolved_idx
    ON task_comments(tenant_id, task_id) WHERE resolved_at IS NULL;

---------------------------------------------------------------
-- KOS-IMP-07: agent presence and activity
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS agent_presence (
    agent_id          UUID PRIMARY KEY REFERENCES agent_profiles(id) ON DELETE CASCADE,
    tenant_id         UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    status            TEXT NOT NULL DEFAULT 'available',
    active_task_count INT NOT NULL DEFAULT 0,
    task_ids          JSONB NOT NULL DEFAULT '[]'::jsonb,
    metadata          JSONB NOT NULL DEFAULT '{}'::jsonb,
    last_seen_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS agent_presence_tenant_seen_idx
    ON agent_presence(tenant_id, last_seen_at DESC);

-- Append-only presence history so the board activity feed can show when an
-- agent came online or reported different work. board_ids is the set of boards
-- touched by task_ids at heartbeat time, which scopes the entry to a board feed.
CREATE TABLE IF NOT EXISTS agent_presence_events (
    id                UUID PRIMARY KEY,
    tenant_id         UUID NOT NULL,
    agent_id          UUID NOT NULL REFERENCES agent_profiles(id) ON DELETE CASCADE,
    status            TEXT NOT NULL DEFAULT 'available',
    active_task_count INT NOT NULL DEFAULT 0,
    task_ids          JSONB NOT NULL DEFAULT '[]'::jsonb,
    board_ids         JSONB NOT NULL DEFAULT '[]'::jsonb,
    at                TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS agent_presence_events_tenant_idx
    ON agent_presence_events(tenant_id, at DESC);
CREATE INDEX IF NOT EXISTS agent_presence_events_agent_idx
    ON agent_presence_events(agent_id, at DESC);
