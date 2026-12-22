-- KOS-IMP-30: provenance for cards an agent files for outstanding work.
--
-- The card itself is an ordinary task (same workflow, events and numbering).
-- This table records which agent filed it, what kind of follow-up it is and
-- which task it came from, so GET /agent/tasks/filed can list exactly the
-- cards an agent filed instead of every task it ever created.

CREATE TABLE IF NOT EXISTS agent_filed_cards (
    id             UUID PRIMARY KEY,
    tenant_id      UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    agent_id       UUID NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    task_id        UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    origin_task_id UUID REFERENCES tasks(id) ON DELETE SET NULL,
    board_id       UUID REFERENCES board_definitions(id) ON DELETE SET NULL,
    kind           TEXT NOT NULL CHECK (kind IN ('follow_up', 'blocker', 'cleanup', 'investigation')),
    blocked_reason TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, task_id)
);
CREATE INDEX IF NOT EXISTS agent_filed_cards_agent_idx
    ON agent_filed_cards(tenant_id, agent_id, created_at DESC);
CREATE INDEX IF NOT EXISTS agent_filed_cards_origin_idx
    ON agent_filed_cards(tenant_id, origin_task_id);
