-- A due-date rule runs once per card and due date; trigger_event names both.
-- The worker may run several replicas, so the database enforces it. A retry or
-- replay repeats the trigger_event of its run on purpose and is not covered.
CREATE UNIQUE INDEX IF NOT EXISTS automation_runs_due_once
    ON automation_runs (automation_id, trigger_event)
    WHERE trigger_type IN ('due_date_approaching', 'due_date_exceeded')
      AND kind = 'run' AND NOT dry_run;
