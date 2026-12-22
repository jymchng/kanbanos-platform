-- Cycles (sprints) group the cards of one board into a time box.
-- A card belongs to at most one cycle; deleting the cycle returns the card
-- to the backlog instead of deleting it.

CREATE TABLE IF NOT EXISTS cycles (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    board_id    UUID NOT NULL REFERENCES board_definitions(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    goal        TEXT NOT NULL DEFAULT '',
    starts_at   TIMESTAMPTZ NOT NULL,
    ends_at     TIMESTAMPTZ NOT NULL,
    status      TEXT NOT NULL DEFAULT 'planned',
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT cycles_dates_valid CHECK (ends_at > starts_at),
    UNIQUE (board_id, name)
);
CREATE INDEX IF NOT EXISTS cycles_board_idx ON cycles(tenant_id, board_id, starts_at);

ALTER TABLE tasks ADD COLUMN IF NOT EXISTS cycle_id UUID REFERENCES cycles(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS tasks_cycle_idx ON tasks(tenant_id, cycle_id);
