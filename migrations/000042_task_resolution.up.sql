-- Terminal transitions can record why a card closed (card #175). The
-- duplicate link reuses the triage column; the resolution filter needs an
-- index just like the other task-list filters.
ALTER TABLE tasks
    ADD COLUMN IF NOT EXISTS resolution TEXT,
    ADD COLUMN IF NOT EXISTS resolved_at TIMESTAMPTZ;

ALTER TABLE tasks
    DROP CONSTRAINT IF EXISTS tasks_resolution_check;
ALTER TABLE tasks
    ADD CONSTRAINT tasks_resolution_check
    CHECK (resolution IS NULL OR resolution IN ('completed', 'duplicate', 'wont_do', 'cancelled'));

CREATE INDEX IF NOT EXISTS tasks_resolution_idx
    ON tasks (tenant_id, resolution)
    WHERE resolution IS NOT NULL;

CREATE INDEX IF NOT EXISTS tasks_duplicate_of_idx
    ON tasks (tenant_id, duplicate_of_task_id)
    WHERE duplicate_of_task_id IS NOT NULL;
