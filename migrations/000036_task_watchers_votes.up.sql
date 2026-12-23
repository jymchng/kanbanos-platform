-- Per-card watchers (notification subscribers) and votes. Both are scoped to
-- the tenant and cascade with the task.
CREATE TABLE IF NOT EXISTS task_watchers (
    tenant_id   UUID NOT NULL,
    task_id     UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    identity_id TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (task_id, identity_id)
);
CREATE INDEX IF NOT EXISTS task_watchers_identity_idx
    ON task_watchers (tenant_id, identity_id, created_at DESC);

CREATE TABLE IF NOT EXISTS task_votes (
    tenant_id   UUID NOT NULL,
    task_id     UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    identity_id TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (task_id, identity_id)
);
CREATE INDEX IF NOT EXISTS task_votes_task_idx ON task_votes (task_id);
CREATE INDEX IF NOT EXISTS task_votes_identity_idx
    ON task_votes (tenant_id, identity_id, created_at DESC);
