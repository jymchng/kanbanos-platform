DROP INDEX IF EXISTS automation_runs_scheduled_once;
ALTER TABLE automation_runs DROP COLUMN IF EXISTS saved_by, DROP COLUMN IF EXISTS automation_key;
ALTER TABLE automation_definitions DROP COLUMN IF EXISTS scheduled_from, DROP COLUMN IF EXISTS updated_by;
