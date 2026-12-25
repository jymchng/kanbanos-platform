-- Lists hierarchy nodes that are in another workspace than their parent.
-- Creating or moving a node like that is refused, but rows from earlier
-- versions stay as they are. Read-only; run it with
--
--   psql "$DATABASE_URL" -f scripts/misplaced-nodes.sql
--
-- Only the topmost node of a misplaced branch is listed: the nodes below it
-- agree with their own parent.
SELECT n.tenant_id, n.id AS node_id, n.name AS node_name, n.workspace_id AS node_workspace_id,
       p.id AS parent_id, p.name AS parent_name, p.workspace_id AS parent_workspace_id,
       n.archived_at IS NOT NULL AS archived
FROM hierarchy_nodes n
JOIN hierarchy_nodes p ON p.tenant_id = n.tenant_id AND p.id = n.parent_id
WHERE n.workspace_id <> p.workspace_id
ORDER BY n.tenant_id, n.path;
