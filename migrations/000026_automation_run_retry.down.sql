DROP INDEX IF EXISTS automation_runs_origin_idx;
DROP INDEX IF EXISTS automation_runs_one_active_child;

ALTER TABLE automation_runs
    DROP COLUMN IF EXISTS origin_run_id,
    DROP COLUMN IF EXISTS kind,
    DROP COLUMN IF EXISTS actor_id;
