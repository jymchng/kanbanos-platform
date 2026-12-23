-- Saved card queries, per user, optionally shared with the tenant so a link
-- can open someone else's saved search.
CREATE TABLE IF NOT EXISTS saved_searches (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    owner_id    TEXT NOT NULL,
    name        TEXT NOT NULL,
    query       TEXT NOT NULL,
    shared      BOOLEAN NOT NULL DEFAULT false,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, owner_id, name)
);
CREATE INDEX IF NOT EXISTS saved_searches_owner_idx
    ON saved_searches (tenant_id, owner_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS saved_searches_shared_idx
    ON saved_searches (tenant_id, shared) WHERE shared;
