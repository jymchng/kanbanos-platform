---------------------------------------------------------------
-- KOS-IMP-17: screenshot attachments
--
-- Bytes are stored by the local storage driver under a content-addressed
-- key (sha256 hex), so the checksum doubles as the storage key. The existing
-- task_attachments table already carries file_name, content_type,
-- size_bytes, storage_key, uploaded_by and created_at.
---------------------------------------------------------------
ALTER TABLE task_attachments
    ADD COLUMN IF NOT EXISTS checksum TEXT NOT NULL DEFAULT '';

-- Downloads and deletes look attachments up by id within a tenant.
CREATE INDEX IF NOT EXISTS task_attachments_tenant_id_idx
    ON task_attachments(tenant_id, id);

-- Content-addressed storage is shared by identical uploads; this index makes
-- the delete-time reference count cheap.
CREATE INDEX IF NOT EXISTS task_attachments_storage_key_idx
    ON task_attachments(storage_key);
