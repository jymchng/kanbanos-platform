-- An agent works on a card only while it is assigned to it and the card is
-- neither cancelled, archived nor deleted. The triggers cancel the agent's open
-- execution in the statement that ends this, whoever sends it. They do not run
-- for other changes of a card. Lock order: agent, card, execution; the triggers
-- need no lock on the agent.
CREATE OR REPLACE FUNCTION cancel_task_executions() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        UPDATE agent_executions
        SET status = 'cancelled', error = 'the card was deleted', finished_at = now(), updated_at = now()
        WHERE task_id = OLD.id AND status IN ('running', 'queued');
        RETURN OLD;
    END IF;
    UPDATE agent_executions
    SET status = 'cancelled', finished_at = now(), updated_at = now(),
        error = CASE WHEN NOT NEW.assignee_ids ? agent_id::text THEN 'the agent is no longer assigned to the card'
                     WHEN NEW.cancelled_at IS NOT NULL THEN 'the card was cancelled'
                     ELSE 'the card was archived' END
    WHERE task_id = NEW.id AND status IN ('running', 'queued')
      AND (NEW.cancelled_at IS NOT NULL OR NEW.archived_at IS NOT NULL OR NOT NEW.assignee_ids ? agent_id::text);
    RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS tasks_cancel_executions ON tasks;
CREATE TRIGGER tasks_cancel_executions AFTER UPDATE OF assignee_ids, cancelled_at, archived_at ON tasks
    FOR EACH ROW WHEN (OLD.assignee_ids IS DISTINCT FROM NEW.assignee_ids
                       OR (OLD.cancelled_at IS NULL AND NEW.cancelled_at IS NOT NULL)
                       OR (OLD.archived_at IS NULL AND NEW.archived_at IS NOT NULL))
    EXECUTE FUNCTION cancel_task_executions();
DROP TRIGGER IF EXISTS tasks_cancel_executions_deleted ON tasks;
CREATE TRIGGER tasks_cancel_executions_deleted BEFORE DELETE ON tasks
    FOR EACH ROW EXECUTE FUNCTION cancel_task_executions();

-- Executions that earlier versions left open. Safe to run again.
UPDATE agent_executions e
SET status = 'cancelled', finished_at = now(), updated_at = now(), error = 'the agent no longer works on the card'
WHERE e.status IN ('running', 'queued')
  AND NOT EXISTS (SELECT 1 FROM tasks t
                  WHERE t.id = e.task_id AND t.tenant_id = e.tenant_id AND t.assignee_ids ? e.agent_id::text
                    AND t.cancelled_at IS NULL AND t.archived_at IS NULL);

-- The server counts an agent's cards from its open executions.
CREATE INDEX IF NOT EXISTS agent_exec_open_idx ON agent_executions(tenant_id, agent_id, task_id)
    WHERE status IN ('running', 'queued');
COMMENT ON COLUMN agent_profiles.active_tasks IS 'Not used since migration 000063; counted from agent_executions.';
