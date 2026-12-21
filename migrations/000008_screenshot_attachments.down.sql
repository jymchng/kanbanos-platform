DROP INDEX IF EXISTS task_attachments_storage_key_idx;
DROP INDEX IF EXISTS task_attachments_tenant_id_idx;
ALTER TABLE task_attachments
    DROP COLUMN IF EXISTS checksum;
