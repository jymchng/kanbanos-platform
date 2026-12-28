-- Columns that a wip_limit_exceeded rule has seen over their limit. The rule
-- runs when a row is added, and the row goes once the column is back within its
-- limit. The primary key lets only one of several workers add it. A row without
-- a column says that the rule's board problem is in the run history.
CREATE TABLE IF NOT EXISTS automation_wip_over (
    tenant_id     UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    automation_id UUID NOT NULL REFERENCES automation_definitions(id) ON DELETE CASCADE,
    board_id      UUID NOT NULL,
    column_key    TEXT NOT NULL,
    since         TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (automation_id, board_id, column_key)
);
CREATE INDEX IF NOT EXISTS automation_wip_over_tenant_idx ON automation_wip_over (tenant_id);
