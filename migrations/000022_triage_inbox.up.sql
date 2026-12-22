-- Triage inbox (card #47).
-- Existing cards are already board work, so the column default is accepted;
-- the task service explicitly starts newly created cards as pending.

ALTER TABLE tasks
    ADD COLUMN IF NOT EXISTS triage_state         TEXT NOT NULL DEFAULT 'accepted',
    ADD COLUMN IF NOT EXISTS triaged_at           TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS triaged_by           TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS triage_note          TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS duplicate_of_task_id UUID REFERENCES tasks(id) ON DELETE SET NULL;

-- The inbox reads pending cards newest first; the partial index keeps it
-- cheap on a large task table.
CREATE INDEX IF NOT EXISTS tasks_triage_pending_idx
    ON tasks (tenant_id, number DESC, id DESC)
    WHERE triage_state = 'pending' AND archived_at IS NULL;

-- Board snapshots keep only accepted/assigned cards.
CREATE INDEX IF NOT EXISTS tasks_board_triage_idx
    ON tasks (tenant_id, board_id, triage_state)
    WHERE archived_at IS NULL;
