DROP TRIGGER IF EXISTS hierarchy_nodes_read_scopes ON hierarchy_nodes;
DROP TRIGGER IF EXISTS board_definitions_read_scopes ON board_definitions;
DROP TRIGGER IF EXISTS roles_read_scopes ON roles;
DROP TRIGGER IF EXISTS memberships_read_scopes ON memberships;
DROP FUNCTION IF EXISTS notify_read_scopes();
ALTER TABLE email_deliveries DROP COLUMN IF EXISTS resource_type, DROP COLUMN IF EXISTS resource_id;
