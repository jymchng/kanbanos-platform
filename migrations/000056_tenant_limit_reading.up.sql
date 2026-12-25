-- Whether people and agents of the tenant read only what a role with "view"
-- covers. Off keeps reading open to the whole tenant. The server refuses to
-- run with it on until every read path applies it (policy.PendingReadPaths).
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS limit_reading BOOLEAN NOT NULL DEFAULT FALSE;

-- Every process keeps the tenants that have it on in memory. The trigger tells
-- them about any change, also one made with SQL.
CREATE OR REPLACE FUNCTION notify_read_limits() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_notify('kanbanos_read_limits', '');
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS tenants_limit_reading_changed ON tenants;
CREATE TRIGGER tenants_limit_reading_changed AFTER UPDATE OF limit_reading ON tenants
    FOR EACH ROW WHEN (OLD.limit_reading IS DISTINCT FROM NEW.limit_reading)
    EXECUTE FUNCTION notify_read_limits();
