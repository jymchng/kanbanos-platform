-- Time tracking per card: one row per worked day/entry, with the author and
-- an optional note. Spent time is summed from these rows; the card's existing
-- estimate_minutes stays the estimate.
CREATE TABLE IF NOT EXISTS task_worklogs (
    id         UUID PRIMARY KEY,
    tenant_id  UUID NOT NULL,
    task_id    UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    author_id  TEXT NOT NULL,
    work_date  DATE NOT NULL,
    minutes    INT NOT NULL CHECK (minutes > 0),
    note       TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS task_worklogs_task_idx
    ON task_worklogs (tenant_id, task_id, work_date DESC, created_at DESC);
CREATE INDEX IF NOT EXISTS task_worklogs_author_idx
    ON task_worklogs (tenant_id, author_id, work_date DESC);
