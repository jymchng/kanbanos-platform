DROP TRIGGER IF EXISTS tasks_cancel_executions_deleted ON tasks;
DROP TRIGGER IF EXISTS tasks_cancel_executions ON tasks;
DROP FUNCTION IF EXISTS cancel_task_executions();
DROP INDEX IF EXISTS agent_exec_open_idx;
COMMENT ON COLUMN agent_profiles.active_tasks IS NULL;
-- The earlier server reads the counter from the column.
UPDATE agent_profiles p
SET active_tasks = (SELECT count(DISTINCT e.task_id) FROM agent_executions e
                    WHERE e.tenant_id = p.tenant_id AND e.agent_id = p.id AND e.status IN ('running', 'queued'));
