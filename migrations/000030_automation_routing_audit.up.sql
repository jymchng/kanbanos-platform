-- Audit trail for alert routing and fallback changes. One row per save that
-- actually changed the routing policy, with the actor and both snapshots.
CREATE TABLE IF NOT EXISTS automation_routing_audit (
    id            UUID PRIMARY KEY,
    tenant_id     UUID NOT NULL,
    automation_id UUID NOT NULL REFERENCES automation_definitions(id) ON DELETE CASCADE,
    actor_id      TEXT NOT NULL,
    actor_type    TEXT NOT NULL DEFAULT '',
    before        JSONB NOT NULL,
    after         JSONB NOT NULL,
    changed_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS automation_routing_audit_idx
    ON automation_routing_audit (tenant_id, automation_id, changed_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS automation_routing_audit_actor_idx
    ON automation_routing_audit (tenant_id, automation_id, actor_id, changed_at DESC);
