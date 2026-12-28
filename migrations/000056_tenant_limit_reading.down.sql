DROP TRIGGER IF EXISTS tenants_limit_reading_changed ON tenants;
DROP FUNCTION IF EXISTS notify_read_limits();
ALTER TABLE tenants DROP COLUMN IF EXISTS limit_reading;
