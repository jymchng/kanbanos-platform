DROP INDEX IF EXISTS tasks_duplicate_of_idx;
DROP INDEX IF EXISTS tasks_resolution_idx;
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_resolution_check;
ALTER TABLE tasks
    DROP COLUMN IF EXISTS resolved_at,
    DROP COLUMN IF EXISTS resolution;
