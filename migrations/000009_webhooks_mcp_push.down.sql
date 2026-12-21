DROP INDEX IF EXISTS webhook_deliveries_tenant_idx;
DROP INDEX IF EXISTS webhook_deliveries_endpoint_idx;
DROP INDEX IF EXISTS webhook_deliveries_due_idx;
DROP TABLE IF EXISTS webhook_deliveries;
ALTER TABLE webhook_endpoints DROP COLUMN IF EXISTS secret;
