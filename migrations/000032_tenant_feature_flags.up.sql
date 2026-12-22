-- Tenant-scoped feature flags. mode is default|off|on|rollout; rollout uses a
-- deterministic tenant bucket against percentage. Unknown keys are allowed so
-- a flag can ship before the code that reads it.
CREATE TABLE IF NOT EXISTS tenant_feature_flags (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    key         TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    mode        TEXT NOT NULL DEFAULT 'default',
    percentage  INT NOT NULL DEFAULT 0 CHECK (percentage BETWEEN 0 AND 100),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, key)
);

CREATE INDEX IF NOT EXISTS tenant_feature_flags_tenant_idx
    ON tenant_feature_flags (tenant_id, key);
