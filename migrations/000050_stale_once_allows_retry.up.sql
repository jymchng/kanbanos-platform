-- A stale rule still runs once per card and state entry, but retries and
-- replays repeat the trigger_event of their run on purpose. The index covered
-- them too, so every retry and replay of a stale run was refused.
DROP INDEX IF EXISTS automation_runs_stale_once;

-- Undo the marker that the down migration sets.
UPDATE automation_runs SET trigger_event = substr(trigger_event, length('retry-of:') + 1)
WHERE trigger_event LIKE 'retry-of:task.stale:%';

CREATE UNIQUE INDEX automation_runs_stale_once
    ON automation_runs (automation_id, trigger_event)
    WHERE trigger_event LIKE 'task.stale:%' AND dry_run = FALSE AND kind = 'run';
