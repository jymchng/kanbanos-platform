DROP INDEX IF EXISTS tasks_board_triage_idx;
DROP INDEX IF EXISTS tasks_triage_pending_idx;

ALTER TABLE tasks
    DROP COLUMN IF EXISTS duplicate_of_task_id,
    DROP COLUMN IF EXISTS triage_note,
    DROP COLUMN IF EXISTS triaged_by,
    DROP COLUMN IF EXISTS triaged_at,
    DROP COLUMN IF EXISTS triage_state;
