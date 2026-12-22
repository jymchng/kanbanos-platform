DELETE FROM automation_runs WHERE dry_run = TRUE;

DROP INDEX IF EXISTS automation_runs_tenant_idx;
DROP INDEX IF EXISTS automation_runs_stale_once;
CREATE UNIQUE INDEX IF NOT EXISTS automation_runs_stale_once
    ON automation_runs (automation_id, trigger_event)
    WHERE trigger_event LIKE 'task.stale:%';

ALTER TABLE automation_runs
    DROP COLUMN IF EXISTS task_id,
    DROP COLUMN IF EXISTS trigger_type,
    DROP COLUMN IF EXISTS dry_run,
    DROP COLUMN IF EXISTS action_results;
