-- Emoji reactions on a card or one of its comments.
CREATE TABLE IF NOT EXISTS task_reactions (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    task_id     UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    target_type TEXT NOT NULL CHECK (target_type IN ('task', 'comment')),
    target_id   UUID NOT NULL,
    emoji       TEXT NOT NULL,
    identity_id UUID NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (target_type, target_id, emoji, identity_id)
);
CREATE INDEX IF NOT EXISTS task_reactions_task_idx
    ON task_reactions (tenant_id, task_id, created_at DESC);
