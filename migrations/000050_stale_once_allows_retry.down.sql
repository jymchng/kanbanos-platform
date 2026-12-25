-- The old index allows one row per trigger_event, so it cannot be created over
-- existing retries and replays of stale runs. They are kept, not deleted: their
-- trigger_event gets the prefix 'retry-of:', which the index does not cover.
-- Everything else about them is unchanged, and the up migration removes the
-- prefix again.
DROP INDEX IF EXISTS automation_runs_stale_once;

UPDATE automation_runs SET trigger_event = 'retry-of:' || trigger_event
WHERE trigger_event LIKE 'task.stale:%' AND dry_run = FALSE AND kind <> 'run';

CREATE UNIQUE INDEX automation_runs_stale_once
    ON automation_runs (automation_id, trigger_event)
    WHERE trigger_event LIKE 'task.stale:%' AND dry_run = FALSE;
