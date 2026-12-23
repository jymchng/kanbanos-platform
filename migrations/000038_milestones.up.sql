-- Milestones / release versions (card #165). A milestone belongs to one
-- workspace, carries an optional release version and due date, and groups
-- cards through tasks.milestone_id.
CREATE TABLE IF NOT EXISTS milestones (
    id           UUID PRIMARY KEY,
    tenant_id    UUID NOT NULL,
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    version      TEXT NOT NULL DEFAULT '',
    description  TEXT NOT NULL DEFAULT '',
    due_date     TIMESTAMPTZ,
    closed_at    TIMESTAMPTZ,
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, name)
);

CREATE INDEX IF NOT EXISTS milestones_workspace_due_idx
    ON milestones (tenant_id, workspace_id, due_date);

ALTER TABLE tasks
    ADD COLUMN IF NOT EXISTS milestone_id UUID REFERENCES milestones(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS tasks_milestone_idx
    ON tasks (tenant_id, milestone_id)
    WHERE milestone_id IS NOT NULL;
