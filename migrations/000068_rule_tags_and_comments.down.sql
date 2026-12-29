UPDATE task_comments
SET body = '[automation:' || automation_key || ':' || split_part(automation_action, '#', 1) || '] ' || body
WHERE automation_key IS NOT NULL;
DROP INDEX IF EXISTS task_comments_automation_idx;
ALTER TABLE task_comments
    DROP COLUMN IF EXISTS automation_key,
    DROP COLUMN IF EXISTS automation_name,
    DROP COLUMN IF EXISTS automation_action;

-- Tags stay on the cards. Those of the tenant's vocabulary get a binding again,
-- also those that never had one, because the difference is not known any more.
INSERT INTO tag_bindings (id, tenant_id, tag_key, target_type, target_id, created_by, created_at)
SELECT gen_random_uuid(), t.tenant_id, g.key, 'task', t.id, 'system', now()
FROM tasks t JOIN tags g ON g.tenant_id = t.tenant_id AND t.tags ? g.key
ON CONFLICT DO NOTHING;
