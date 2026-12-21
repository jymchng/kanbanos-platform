-- Revert KOS-IMP-14 cancellation metadata.
BEGIN;

DROP INDEX IF EXISTS tasks_cancelled_idx;
ALTER TABLE tasks DROP COLUMN IF EXISTS cancelled_from_state;
ALTER TABLE tasks DROP COLUMN IF EXISTS cancel_reason;
ALTER TABLE tasks DROP COLUMN IF EXISTS cancelled_by;
ALTER TABLE tasks DROP COLUMN IF EXISTS cancelled_at;

COMMIT;
