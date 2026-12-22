-- A stale rule fires once per card/state entry. The worker may run several
-- replicas, so enforce the once-only key in the database instead of relying
-- on the check-then-insert in the scanner.
CREATE UNIQUE INDEX IF NOT EXISTS automation_runs_stale_once
    ON automation_runs (automation_id, trigger_event)
    WHERE trigger_event LIKE 'task.stale:%';
