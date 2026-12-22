-- Automation run history gains the audited task, trigger, dry-run marker and
-- per-action outcomes. Dry runs are recorded too, so the stale once-only index
-- must ignore them.
ALTER TABLE automation_runs
    ADD COLUMN IF NOT EXISTS task_id UUID,
    ADD COLUMN IF NOT EXISTS trigger_type TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS dry_run BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS action_results JSONB NOT NULL DEFAULT '[]'::jsonb;

DROP INDEX IF EXISTS automation_runs_stale_once;
CREATE UNIQUE INDEX IF NOT EXISTS automation_runs_stale_once
    ON automation_runs (automation_id, trigger_event)
    WHERE trigger_event LIKE 'task.stale:%' AND dry_run = FALSE;

CREATE INDEX IF NOT EXISTS automation_runs_tenant_idx
    ON automation_runs (tenant_id, automation_id, started_at DESC);
