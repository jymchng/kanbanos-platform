-- A retry/replay run points at the run it derives from. Only one child run may
-- be in flight at a time, which makes a double-click a 409 instead of two
-- executions.
ALTER TABLE automation_runs
    ADD COLUMN IF NOT EXISTS origin_run_id UUID,
    ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'run',
    ADD COLUMN IF NOT EXISTS actor_id TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS automation_runs_one_active_child
    ON automation_runs (origin_run_id)
    WHERE origin_run_id IS NOT NULL AND status = 'running';

CREATE INDEX IF NOT EXISTS automation_runs_origin_idx
    ON automation_runs (tenant_id, origin_run_id, started_at DESC);
