-- Earlier versions left executions open when a card was released, opened a
-- second one when a card was claimed again, and counted claims, releases and
-- results wrongly. Put both right once; the server keeps them right from now on.
-- Safe to run again.

-- The agent does not hold the card any more, or the card is gone.
UPDATE agent_executions e
SET status = 'cancelled', finished_at = now(), updated_at = now()
WHERE e.status IN ('running', 'queued')
  AND NOT EXISTS (SELECT 1 FROM tasks t
                  WHERE t.id = e.task_id AND t.tenant_id = e.tenant_id AND t.assignee_ids ? e.agent_id::text);

-- One open execution per agent and card: the newest, which the last claim returned.
UPDATE agent_executions e
SET status = 'cancelled', finished_at = now(), updated_at = now()
WHERE e.status IN ('running', 'queued')
  AND EXISTS (SELECT 1 FROM agent_executions n
              WHERE n.tenant_id = e.tenant_id AND n.agent_id = e.agent_id AND n.task_id = e.task_id
                AND n.status IN ('running', 'queued') AND (n.created_at, n.id) > (e.created_at, e.id));

UPDATE agent_profiles p
SET active_tasks = c.held
FROM (SELECT a.id, count(DISTINCT e.task_id) AS held
      FROM agent_profiles a
      LEFT JOIN agent_executions e ON e.agent_id = a.id AND e.tenant_id = a.tenant_id AND e.status IN ('running', 'queued')
      GROUP BY a.id) c
WHERE c.id = p.id AND p.active_tasks <> c.held;
