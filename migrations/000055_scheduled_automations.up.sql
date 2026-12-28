-- A scheduled rule does not run for due times up to scheduled_from: the moment
-- it was created or enabled, or its trigger changed.
ALTER TABLE automation_definitions
    ADD COLUMN IF NOT EXISTS updated_by TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS scheduled_from TIMESTAMPTZ NOT NULL DEFAULT now();

-- Who is answerable for a run: the rule's key and who had last saved it.
ALTER TABLE automation_runs
    ADD COLUMN IF NOT EXISTS automation_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS saved_by TEXT NOT NULL DEFAULT '';

-- A scheduled rule runs once per due time, which trigger_event names. Several
-- workers may scan at once, so the database enforces it. A retry or replay
-- repeats the trigger_event of its run on purpose and is not covered.
CREATE UNIQUE INDEX IF NOT EXISTS automation_runs_scheduled_once
    ON automation_runs (automation_id, trigger_event)
    WHERE trigger_type = 'scheduled' AND kind = 'run' AND NOT dry_run;
