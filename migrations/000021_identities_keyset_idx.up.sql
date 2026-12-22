-- Keyset pagination of the identity directory orders by (created_at, id)
-- within a tenant, so the cursor page can walk the index instead of sorting.
CREATE INDEX IF NOT EXISTS identities_tenant_created_id_idx
    ON identities (tenant_id, created_at, id);
