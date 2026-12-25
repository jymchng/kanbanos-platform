-- Lists stored workspace, board, node and task ids that do not belong to the
-- tenant of the row that holds them. Requests with such ids are refused, but
-- rows from earlier versions stay as they are. Read-only; run it with
--
--   psql "$DATABASE_URL" -f scripts/foreign-references.sql
--
-- tenant_id and row_id identify the row, source is its table and column.
-- found_in is 'another tenant', or 'nowhere' when the record does not exist
-- (any more), which is harmless for filters and memberships of deleted boards.
WITH refs (source, row_id, tenant_id, kind, referenced_id) AS (
              SELECT 'agent_event_subscriptions.board_id', id, tenant_id, 'board', board_id::text FROM agent_event_subscriptions
    UNION ALL SELECT 'agent_event_subscriptions.task_id', id, tenant_id, 'task', task_id::text FROM agent_event_subscriptions
    UNION ALL SELECT 'agent_filed_cards.board_id', id, tenant_id, 'board', board_id::text FROM agent_filed_cards
    UNION ALL SELECT 'automation_definitions.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM automation_definitions
    UNION ALL SELECT 'automation_definitions.trigger', id, tenant_id, 'board', NULLIF(trigger #>> '{config,board_id}', '') FROM automation_definitions
    UNION ALL SELECT 'automation_definitions.execution_policy', a.id, a.tenant_id, 'board', NULLIF(route ->> 'board_id', '')
                FROM automation_definitions a,
                     jsonb_path_query(a.execution_policy, 'lax $.alert_routing[*]') route
    UNION ALL SELECT 'board_definitions.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM board_definitions
    UNION ALL SELECT 'board_definitions.owner_node_id', id, tenant_id, 'node', owner_node_id::text FROM board_definitions
    UNION ALL SELECT 'board_views.board_id', id, tenant_id, 'board', board_id::text FROM board_views
    UNION ALL SELECT 'card_templates.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM card_templates
    UNION ALL SELECT 'card_templates.board_id', id, tenant_id, 'board', board_id::text FROM card_templates
    UNION ALL SELECT 'components.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM components
    UNION ALL SELECT 'configuration_definitions.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM configuration_definitions
    UNION ALL SELECT 'configuration_definitions.scope_id', id, tenant_id,
                     CASE scope_type WHEN 'hierarchy_node' THEN 'node' ELSE scope_type END, scope_id::text FROM configuration_definitions
    UNION ALL SELECT 'cycles.board_id', id, tenant_id, 'board', board_id::text FROM cycles
    UNION ALL SELECT 'entities.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM entities
    UNION ALL SELECT 'entities.hierarchy_node_id', id, tenant_id, 'node', hierarchy_node_id::text FROM entities
    UNION ALL SELECT 'entity_type_definitions.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM entity_type_definitions
    UNION ALL SELECT 'hierarchy_node_relationships.from_node_id', id, tenant_id, 'node', from_node_id::text FROM hierarchy_node_relationships
    UNION ALL SELECT 'hierarchy_node_relationships.to_node_id', id, tenant_id, 'node', to_node_id::text FROM hierarchy_node_relationships
    UNION ALL SELECT 'hierarchy_nodes.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM hierarchy_nodes
    UNION ALL SELECT 'hierarchy_nodes.parent_id', id, tenant_id, 'node', parent_id::text FROM hierarchy_nodes
    UNION ALL SELECT 'memberships.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM memberships
    UNION ALL SELECT 'memberships.resource_id', id, tenant_id,
                     CASE resource_type WHEN 'hierarchy_node' THEN 'node' ELSE resource_type END, resource_id::text FROM memberships
    UNION ALL SELECT 'milestones.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM milestones
    UNION ALL SELECT 'tags.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM tags
    UNION ALL SELECT 'task_type_definitions.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM task_type_definitions
    UNION ALL SELECT 'tasks.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM tasks
    UNION ALL SELECT 'tasks.board_id', id, tenant_id, 'board', board_id::text FROM tasks
    UNION ALL SELECT 'tasks.node_id', id, tenant_id, 'node', node_id::text FROM tasks
    UNION ALL SELECT 'versions.workspace_id', id, tenant_id, 'workspace', workspace_id::text FROM versions
), records (kind, id, tenant_id) AS (
              SELECT 'tenant', id::text, id FROM tenants
    UNION ALL SELECT 'workspace', id::text, tenant_id FROM workspaces
    UNION ALL SELECT 'board', id::text, tenant_id FROM board_definitions
    UNION ALL SELECT 'node', id::text, tenant_id FROM hierarchy_nodes
    UNION ALL SELECT 'task', id::text, tenant_id FROM tasks
)
SELECT refs.tenant_id, refs.source, refs.row_id, refs.referenced_id,
       CASE WHEN records.id IS NULL THEN 'nowhere' ELSE 'another tenant' END AS found_in
FROM refs
LEFT JOIN records ON records.kind = refs.kind AND records.id = lower(refs.referenced_id)
WHERE refs.referenced_id IS NOT NULL
  AND records.tenant_id IS DISTINCT FROM refs.tenant_id
ORDER BY found_in, refs.tenant_id, refs.source, refs.row_id;
