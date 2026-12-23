-- Reusable issue forms: type + required fields + checklist/defaults.
CREATE TABLE IF NOT EXISTS card_templates (
    id                     UUID PRIMARY KEY,
    tenant_id              UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    workspace_id           UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    board_id               UUID REFERENCES board_definitions(id) ON DELETE SET NULL,
    name                   TEXT NOT NULL,
    description            TEXT NOT NULL DEFAULT '',
    type_key               TEXT NOT NULL,
    priority               TEXT NOT NULL DEFAULT '',
    required_fields        JSONB NOT NULL DEFAULT '[]'::jsonb,
    checklist              JSONB NOT NULL DEFAULT '[]'::jsonb,
    default_labels         JSONB NOT NULL DEFAULT '[]'::jsonb,
    default_assignee_ids   JSONB NOT NULL DEFAULT '[]'::jsonb,
    attributes             JSONB NOT NULL DEFAULT '{}'::jsonb,
    active                 BOOLEAN NOT NULL DEFAULT TRUE,
    created_by             TEXT NOT NULL,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, workspace_id, name)
);
CREATE INDEX IF NOT EXISTS card_templates_workspace_idx
    ON card_templates (tenant_id, workspace_id, active, name);
