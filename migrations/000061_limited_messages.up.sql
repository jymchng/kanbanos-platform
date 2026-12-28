-- Limited reading for messages (card #383).

-- What an email is about, so that it is only sent and listed while the
-- recipient may read it. Older rows have it in the last line of their text.
ALTER TABLE email_deliveries
    ADD COLUMN IF NOT EXISTS resource_type TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS resource_id   TEXT NOT NULL DEFAULT '';
UPDATE email_deliveries
SET resource_type = substring(text_body FROM E'\nResource: ([a-z_]+)/[^\n]+\n\n--\nKanbanOS notifications\n$'),
    resource_id   = substring(text_body FROM E'\nResource: [a-z_]+/([^\n]+)\n\n--\nKanbanOS notifications\n$')
WHERE resource_type = '' AND text_body ~ E'\nResource: [a-z_]+/[^\n]+\n\n--\nKanbanOS notifications\n$';

-- An open WebSocket keeps what its owner may read in memory. This tells the
-- servers when that may have changed: people, roles, and new or moved boards
-- and nodes. It says nothing while no tenant limits reading.
CREATE OR REPLACE FUNCTION notify_read_scopes() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM tenants WHERE limit_reading) THEN
        PERFORM pg_notify('kanbanos_read_scopes', '');
    END IF;
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS memberships_read_scopes ON memberships;
CREATE TRIGGER memberships_read_scopes AFTER INSERT OR UPDATE OR DELETE ON memberships
    FOR EACH STATEMENT EXECUTE FUNCTION notify_read_scopes();
DROP TRIGGER IF EXISTS roles_read_scopes ON roles;
CREATE TRIGGER roles_read_scopes AFTER INSERT OR UPDATE OR DELETE ON roles
    FOR EACH STATEMENT EXECUTE FUNCTION notify_read_scopes();
DROP TRIGGER IF EXISTS board_definitions_read_scopes ON board_definitions;
CREATE TRIGGER board_definitions_read_scopes AFTER INSERT OR UPDATE OF owner_node_id OR DELETE ON board_definitions
    FOR EACH STATEMENT EXECUTE FUNCTION notify_read_scopes();
DROP TRIGGER IF EXISTS hierarchy_nodes_read_scopes ON hierarchy_nodes;
CREATE TRIGGER hierarchy_nodes_read_scopes AFTER INSERT OR UPDATE OF parent_id OR DELETE ON hierarchy_nodes
    FOR EACH STATEMENT EXECUTE FUNCTION notify_read_scopes();
