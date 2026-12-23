-- Components (modules) and versions are tenant/workspace catalogs. A card can
-- link several of each: components it belongs to, versions it affects and
-- versions that fix it.
CREATE TABLE IF NOT EXISTS components (
    id           UUID PRIMARY KEY,
    tenant_id    UUID NOT NULL,
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    key          TEXT NOT NULL,
    name         TEXT NOT NULL,
    owner_id     TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, workspace_id, key)
);

CREATE TABLE IF NOT EXISTS versions (
    id           UUID PRIMARY KEY,
    tenant_id    UUID NOT NULL,
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    released     BOOLEAN NOT NULL DEFAULT FALSE,
    release_date DATE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, workspace_id, name)
);

CREATE TABLE IF NOT EXISTS task_components (
    task_id      UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    component_id UUID NOT NULL REFERENCES components(id) ON DELETE CASCADE,
    PRIMARY KEY (task_id, component_id)
);
CREATE INDEX IF NOT EXISTS task_components_component_idx ON task_components (component_id);

CREATE TABLE IF NOT EXISTS task_affects_versions (
    task_id    UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    version_id UUID NOT NULL REFERENCES versions(id) ON DELETE CASCADE,
    PRIMARY KEY (task_id, version_id)
);
CREATE INDEX IF NOT EXISTS task_affects_versions_version_idx ON task_affects_versions (version_id);

CREATE TABLE IF NOT EXISTS task_fix_versions (
    task_id    UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    version_id UUID NOT NULL REFERENCES versions(id) ON DELETE CASCADE,
    PRIMARY KEY (task_id, version_id)
);
CREATE INDEX IF NOT EXISTS task_fix_versions_version_idx ON task_fix_versions (version_id);
