-- Lists records that earlier versions could leave behind when an operation with
-- several writes failed halfway. Such operations are all or nothing now, but old
-- leftovers stay as they are. Read-only; run it with
--
--   psql "$DATABASE_URL" -f scripts/incomplete-writes.sql
--
-- problem says what is missing, row_id is the record and name helps to find it.
-- The runbook (docs/operations/runbook.md, section 7) says what to do with each.
SELECT 'configuration without a version' AS problem, tenant_id, id AS row_id, domain || '/' || key AS name
  FROM configuration_definitions d
 WHERE NOT EXISTS (SELECT 1 FROM configuration_versions v WHERE v.definition_id = d.id)
UNION ALL
-- The engine tables lack what was published, so it has no effect.
SELECT 'published configuration without effect', tenant_id, id, domain || '/' || key
  FROM configuration_definitions d
 WHERE EXISTS (SELECT 1 FROM configuration_versions v WHERE v.definition_id = d.id AND v.status = 'published')
   AND CASE domain
         WHEN 'workflow' THEN NOT EXISTS (
              SELECT 1 FROM workflow_definitions w
               WHERE w.tenant_id = d.tenant_id AND w.id = d.id
                 AND w.version = (SELECT max(version) FROM configuration_versions v WHERE v.definition_id = d.id AND v.status = 'published'))
         WHEN 'task_type' THEN NOT EXISTS (
              SELECT 1 FROM task_type_definitions t
               WHERE t.tenant_id = d.tenant_id
                 AND t.key IN (SELECT COALESCE(NULLIF(v.document ->> 'key', ''), d.key)
                                 FROM configuration_versions v WHERE v.definition_id = d.id AND v.status = 'published'))
         WHEN 'hierarchy_schema' THEN NOT EXISTS (
              SELECT 1 FROM hierarchy_node_types n WHERE n.tenant_id = d.tenant_id AND n.schema_id = d.id)
         ELSE FALSE END
UNION ALL
SELECT 'person who cannot sign in', tenant_id, id, username
  FROM identities i
 WHERE type = 'human' AND NOT EXISTS (SELECT 1 FROM credentials c WHERE c.identity_id = i.id)
UNION ALL
SELECT 'agent without a profile', tenant_id, id, username
  FROM identities i
 WHERE type = 'agent' AND NOT EXISTS (SELECT 1 FROM agent_profiles p WHERE p.id = i.id)
UNION ALL
SELECT 'agent without a token', tenant_id, id, username
  FROM identities i
 WHERE type = 'agent' AND EXISTS (SELECT 1 FROM agent_profiles p WHERE p.id = i.id)
   AND NOT EXISTS (SELECT 1 FROM credentials c WHERE c.identity_id = i.id)
UNION ALL
SELECT 'tenant without a workspace', id, id, slug
  FROM tenants t
 WHERE NOT EXISTS (SELECT 1 FROM workspaces w WHERE w.tenant_id = t.id);
