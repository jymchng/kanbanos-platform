DROP INDEX IF EXISTS tasks_milestone_idx;
ALTER TABLE tasks DROP COLUMN IF EXISTS milestone_id;
DROP INDEX IF EXISTS milestones_workspace_due_idx;
DROP TABLE IF EXISTS milestones;
