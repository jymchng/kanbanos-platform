-- KanbanOS initial schema (PRD 28.1).
-- Core relational tables + JSONB extensible attributes. Tenant isolation is
-- enforced by tenant_id columns on every tenant-owned table and by
-- tenant-aware queries in the repository layer (RLS migration provided
-- separately as defense in depth).

BEGIN;

-- Required for trigram title search on tasks.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE IF NOT EXISTS schema_migrations (
    version    BIGINT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

---------------------------------------------------------------
-- Tenants and workspaces (PRD 7)
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS tenants (
    id           UUID PRIMARY KEY,
    name         TEXT NOT NULL,
    slug         TEXT NOT NULL UNIQUE,
    description  TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'active',
    config       JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived_at  TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS workspaces (
    id           UUID PRIMARY KEY,
    tenant_id    UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    slug         TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'active',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived_at  TIMESTAMPTZ,
    UNIQUE (tenant_id, slug)
);

---------------------------------------------------------------
-- Identity engine (PRD 16)
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS identities (
    id           UUID PRIMARY KEY,
    tenant_id    UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    type         TEXT NOT NULL, -- human | agent | service_account
    username     TEXT NOT NULL DEFAULT '',
    display_name TEXT NOT NULL,
    email        TEXT NOT NULL DEFAULT '',
    avatar_url   TEXT NOT NULL DEFAULT '',
    description  TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'active',
    metadata     JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS identities_username_uq ON identities(tenant_id, username) WHERE username <> '';
CREATE UNIQUE INDEX IF NOT EXISTS identities_email_uq ON identities(tenant_id, email) WHERE email <> '';
CREATE INDEX IF NOT EXISTS identities_tenant_type_idx ON identities(tenant_id, type);

CREATE TABLE IF NOT EXISTS credentials (
    id           UUID PRIMARY KEY,
    tenant_id    UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    identity_id  UUID NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    type         TEXT NOT NULL, -- password | api_key | agent_token
    name         TEXT NOT NULL DEFAULT '',
    prefix       TEXT NOT NULL UNIQUE,
    secret_hash  TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'active',
    expires_at   TIMESTAMPTZ,
    last_used_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS credentials_identity_idx ON credentials(identity_id);

CREATE TABLE IF NOT EXISTS memberships (
    id            UUID PRIMARY KEY,
    tenant_id     UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    workspace_id  UUID REFERENCES workspaces(id) ON DELETE CASCADE,
    identity_id   UUID NOT NULL REFERENCES identities(id) ON DELETE CASCADE,
    resource_type TEXT NOT NULL, -- tenant | workspace | hierarchy_node | board
    resource_id   UUID,
    role_keys     JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS memberships_identity_idx ON memberships(identity_id);
CREATE INDEX IF NOT EXISTS memberships_tenant_idx ON memberships(tenant_id, resource_type, resource_id);

---------------------------------------------------------------
-- Configuration engine (PRD 8)
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS configuration_definitions (
    id             UUID PRIMARY KEY,
    tenant_id      UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    workspace_id   UUID REFERENCES workspaces(id) ON DELETE CASCADE,
    domain         TEXT NOT NULL, -- hierarchy_schema | workflow | entity_type | ...
    key            TEXT NOT NULL,
    name           TEXT NOT NULL,
    description    TEXT NOT NULL DEFAULT '',
    parent_id      UUID REFERENCES configuration_definitions(id),
    parent_version INT,
    scope_type     TEXT NOT NULL DEFAULT 'tenant',
    scope_id       UUID,
    latest_version INT NOT NULL DEFAULT 0,
    status         TEXT NOT NULL DEFAULT 'draft',
    created_by     TEXT NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, domain, key)
);
CREATE INDEX IF NOT EXISTS config_defs_domain_idx ON configuration_definitions(tenant_id, domain, status);

CREATE TABLE IF NOT EXISTS configuration_versions (
    id             UUID PRIMARY KEY,
    definition_id  UUID NOT NULL REFERENCES configuration_definitions(id) ON DELETE CASCADE,
    tenant_id      UUID NOT NULL,
    version        INT NOT NULL,
    status         TEXT NOT NULL DEFAULT 'draft',
    document       JSONB NOT NULL,
    change_summary TEXT NOT NULL DEFAULT '',
    created_by     TEXT NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_by   TEXT,
    published_at   TIMESTAMPTZ,
    UNIQUE (definition_id, version)
);

---------------------------------------------------------------
-- Hierarchy engine (PRD 9) - generic, configuration-driven
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS hierarchy_node_types (
    id                  UUID PRIMARY KEY,
    tenant_id           UUID NOT NULL,
    schema_id           UUID NOT NULL, -- configuration_definitions.id
    key                 TEXT NOT NULL,
    label_singular      TEXT NOT NULL,
    label_plural        TEXT NOT NULL,
    description         TEXT NOT NULL DEFAULT '',
    icon                TEXT NOT NULL DEFAULT '',
    color               TEXT NOT NULL DEFAULT '',
    is_container        BOOLEAN NOT NULL DEFAULT TRUE,
    is_board            BOOLEAN NOT NULL DEFAULT FALSE,
    sort_order          INT NOT NULL DEFAULT 0,
    active              BOOLEAN NOT NULL DEFAULT TRUE,
    metadata_schema     JSONB,
    allowed_operations  JSONB,
    default_permissions JSONB,
    UNIQUE (schema_id, key)
);
CREATE INDEX IF NOT EXISTS hierarchy_node_types_tenant_idx ON hierarchy_node_types(tenant_id, schema_id);

CREATE TABLE IF NOT EXISTS hierarchy_relationship_rules (
    id           UUID PRIMARY KEY,
    tenant_id    UUID NOT NULL,
    schema_id    UUID NOT NULL,
    parent_key   TEXT NOT NULL,
    child_key    TEXT NOT NULL,
    min_children INT,
    max_children INT,
    required     BOOLEAN NOT NULL DEFAULT FALSE,
    ordered      BOOLEAN NOT NULL DEFAULT FALSE,
    metadata     JSONB,
    UNIQUE (schema_id, parent_key, child_key)
);

CREATE TABLE IF NOT EXISTS hierarchy_nodes (
    id           UUID PRIMARY KEY,
    tenant_id    UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    schema_id    UUID NOT NULL,
    node_type_key TEXT NOT NULL,
    parent_id    UUID REFERENCES hierarchy_nodes(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    metadata     JSONB NOT NULL DEFAULT '{}'::jsonb,
    path         TEXT NOT NULL, -- materialized path "/<id>/<id>/"
    depth        INT NOT NULL DEFAULT 0,
    position     INT NOT NULL DEFAULT 0,
    created_by   TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived_at  TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS hierarchy_nodes_parent_idx ON hierarchy_nodes(tenant_id, parent_id);
CREATE INDEX IF NOT EXISTS hierarchy_nodes_workspace_idx ON hierarchy_nodes(workspace_id);
CREATE INDEX IF NOT EXISTS hierarchy_nodes_path_idx ON hierarchy_nodes(tenant_id, path text_pattern_ops);
CREATE INDEX IF NOT EXISTS hierarchy_nodes_type_idx ON hierarchy_nodes(tenant_id, schema_id, node_type_key);

-- Cross-hierarchy typed relationships (PRD 9.9)
CREATE TABLE IF NOT EXISTS hierarchy_node_relationships (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL,
    from_node_id UUID NOT NULL REFERENCES hierarchy_nodes(id) ON DELETE CASCADE,
    to_node_id   UUID NOT NULL REFERENCES hierarchy_nodes(id) ON DELETE CASCADE,
    rel_type    TEXT NOT NULL, -- related_to | depends_on | owned_by | ...
    metadata    JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_by  TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS hierarchy_node_rel_from_idx ON hierarchy_node_relationships(from_node_id, rel_type);
CREATE INDEX IF NOT EXISTS hierarchy_node_rel_to_idx ON hierarchy_node_relationships(to_node_id, rel_type);

---------------------------------------------------------------
-- Entity engine (PRD 10)
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS entity_type_definitions (
    id                  UUID PRIMARY KEY,
    tenant_id           UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    workspace_id        UUID REFERENCES workspaces(id) ON DELETE CASCADE,
    key                 TEXT NOT NULL,
    name                TEXT NOT NULL,
    description         TEXT NOT NULL DEFAULT '',
    icon                TEXT NOT NULL DEFAULT '',
    color               TEXT NOT NULL DEFAULT '',
    is_hierarchy_bound  BOOLEAN NOT NULL DEFAULT FALSE,
    bound_node_types    JSONB,
    attributes          JSONB NOT NULL DEFAULT '[]'::jsonb,
    default_permissions JSONB,
    lifecycle_statuses  JSONB,
    display_config      JSONB,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, key)
);

CREATE TABLE IF NOT EXISTS entities (
    id                UUID PRIMARY KEY,
    tenant_id         UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    workspace_id      UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    type_key          TEXT NOT NULL,
    hierarchy_node_id UUID REFERENCES hierarchy_nodes(id) ON DELETE SET NULL,
    title             TEXT NOT NULL,
    status            TEXT NOT NULL DEFAULT '',
    attributes        JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_by        TEXT NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived_at       TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS entities_tenant_type_idx ON entities(tenant_id, workspace_id, type_key);
CREATE INDEX IF NOT EXISTS entities_node_idx ON entities(hierarchy_node_id);
CREATE INDEX IF NOT EXISTS entities_attributes_gin ON entities USING GIN (attributes jsonb_path_ops);

CREATE TABLE IF NOT EXISTS entity_relationships (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL,
    def_key     TEXT NOT NULL,
    source_id   UUID NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
    target_id   UUID NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
    metadata    JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_by  TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS entity_rel_source_idx ON entity_relationships(source_id, def_key);
CREATE INDEX IF NOT EXISTS entity_rel_target_idx ON entity_relationships(target_id, def_key);

---------------------------------------------------------------
-- Board engine (PRD 11)
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS board_types (
    id                  UUID PRIMARY KEY,
    tenant_id           UUID NOT NULL,
    key                 TEXT NOT NULL,
    name                TEXT NOT NULL,
    description         TEXT NOT NULL DEFAULT '',
    icon                TEXT NOT NULL DEFAULT '',
    presentation_config JSONB NOT NULL DEFAULT '{}'::jsonb,
    UNIQUE (tenant_id, key)
);

CREATE TABLE IF NOT EXISTS board_definitions (
    id               UUID PRIMARY KEY,
    tenant_id        UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    workspace_id     UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    key              TEXT NOT NULL,
    name             TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    icon             TEXT NOT NULL DEFAULT '',
    color            TEXT NOT NULL DEFAULT '',
    type_key         TEXT NOT NULL DEFAULT 'kanban',
    workflow_key     TEXT NOT NULL,
    task_types       JSONB,
    owner_node_id    UUID REFERENCES hierarchy_nodes(id) ON DELETE SET NULL,
    owner_identity_id UUID,
    columns          JSONB NOT NULL DEFAULT '[]'::jsonb,
    swimlanes        JSONB NOT NULL DEFAULT '{"mode":"none"}'::jsonb,
    filters          JSONB,
    wip              JSONB NOT NULL DEFAULT '{"behavior":"warn"}'::jsonb,
    default_view     TEXT NOT NULL DEFAULT 'kanban',
    allowed_views    JSONB NOT NULL DEFAULT '["kanban","table","list","calendar"]'::jsonb,
    card_fields      JSONB,
    created_by       TEXT NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived_at      TIMESTAMPTZ,
    UNIQUE (tenant_id, workspace_id, key)
);
CREATE INDEX IF NOT EXISTS board_defs_workspace_idx ON board_definitions(workspace_id);
CREATE INDEX IF NOT EXISTS board_defs_node_idx ON board_definitions(owner_node_id);

CREATE TABLE IF NOT EXISTS board_views (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL,
    board_id    UUID REFERENCES board_definitions(id) ON DELETE CASCADE,
    owner_id    TEXT NOT NULL,
    name        TEXT NOT NULL,
    view_type   TEXT NOT NULL,
    config      JSONB NOT NULL DEFAULT '{}'::jsonb,
    sharing     TEXT NOT NULL DEFAULT 'private',
    shared_with JSONB,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

---------------------------------------------------------------
-- Workflow engine (PRD 12)
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS workflow_definitions (
    id           UUID NOT NULL, -- configuration_definitions.id
    tenant_id    UUID NOT NULL,
    key          TEXT NOT NULL,
    version      INT NOT NULL,
    document     JSONB NOT NULL,
    published_by TEXT NOT NULL,
    published_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (id, version)
);
CREATE INDEX IF NOT EXISTS workflow_defs_key_idx ON workflow_definitions(tenant_id, key, version DESC);

CREATE TABLE IF NOT EXISTS workflow_instances (
    id               UUID PRIMARY KEY,
    tenant_id        UUID NOT NULL,
    workflow_key     TEXT NOT NULL,
    workflow_version INT NOT NULL,
    task_id          UUID NOT NULL UNIQUE,
    current_state    TEXT NOT NULL,
    entered_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS workflow_instances_state_idx ON workflow_instances(tenant_id, current_state);

CREATE TABLE IF NOT EXISTS workflow_transition_history (
    id               UUID PRIMARY KEY,
    tenant_id        UUID NOT NULL,
    task_id          UUID NOT NULL,
    workflow_key     TEXT NOT NULL,
    workflow_version INT NOT NULL,
    from_state       TEXT NOT NULL,
    to_state         TEXT NOT NULL,
    transition_key   TEXT NOT NULL DEFAULT '',
    actor_type       TEXT NOT NULL,
    actor_id         TEXT NOT NULL,
    note             TEXT NOT NULL DEFAULT '',
    at               TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS wf_history_task_idx ON workflow_transition_history(tenant_id, task_id, at DESC);

---------------------------------------------------------------
-- Task engine (PRD 13)
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS task_type_definitions (
    id                   UUID PRIMARY KEY,
    tenant_id            UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    workspace_id         UUID REFERENCES workspaces(id) ON DELETE CASCADE,
    key                  TEXT NOT NULL,
    name                 TEXT NOT NULL,
    description          TEXT NOT NULL DEFAULT '',
    icon                 TEXT NOT NULL DEFAULT '',
    color                TEXT NOT NULL DEFAULT '',
    workflow_key         TEXT NOT NULL,
    required_capabilities JSONB,
    allow_children       BOOLEAN NOT NULL DEFAULT TRUE,
    attribute_schema     JSONB NOT NULL DEFAULT '[]'::jsonb,
    default_permissions  JSONB,
    sort_order           INT NOT NULL DEFAULT 0,
    active               BOOLEAN NOT NULL DEFAULT TRUE,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, key)
);

CREATE TABLE IF NOT EXISTS workspace_sequences (
    workspace_id UUID PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    next_number  BIGINT NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS tasks (
    id               UUID PRIMARY KEY,
    tenant_id        UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    workspace_id     UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    number           BIGINT NOT NULL,
    type_key         TEXT NOT NULL,
    title            TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    workflow_key     TEXT NOT NULL,
    workflow_version INT NOT NULL,
    state_key        TEXT NOT NULL,
    priority         TEXT NOT NULL DEFAULT '',
    assignee_ids     JSONB NOT NULL DEFAULT '[]'::jsonb,
    reporter_id      TEXT NOT NULL DEFAULT '',
    creator_id       TEXT NOT NULL,
    board_id         UUID REFERENCES board_definitions(id) ON DELETE SET NULL,
    node_id          UUID REFERENCES hierarchy_nodes(id) ON DELETE SET NULL,
    parent_id        UUID REFERENCES tasks(id) ON DELETE SET NULL,
    start_date       TIMESTAMPTZ,
    due_date         TIMESTAMPTZ,
    estimate_minutes INT,
    actual_minutes   INT,
    attributes       JSONB NOT NULL DEFAULT '{}'::jsonb,
    tags             JSONB NOT NULL DEFAULT '[]'::jsonb,
    version          INT NOT NULL DEFAULT 1,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived_at      TIMESTAMPTZ,
    UNIQUE (tenant_id, workspace_id, number)
);
CREATE INDEX IF NOT EXISTS tasks_board_idx ON tasks(tenant_id, board_id, archived_at);
CREATE INDEX IF NOT EXISTS tasks_state_idx ON tasks(tenant_id, workspace_id, state_key);
CREATE INDEX IF NOT EXISTS tasks_parent_idx ON tasks(parent_id);
CREATE INDEX IF NOT EXISTS tasks_node_idx ON tasks(node_id);
CREATE INDEX IF NOT EXISTS tasks_due_idx ON tasks(due_date);
CREATE INDEX IF NOT EXISTS tasks_assignee_gin ON tasks USING GIN (assignee_ids jsonb_path_ops);
CREATE INDEX IF NOT EXISTS tasks_tags_gin ON tasks USING GIN (tags jsonb_path_ops);
CREATE INDEX IF NOT EXISTS tasks_title_trgm ON tasks USING GIN (title gin_trgm_ops);

CREATE TABLE IF NOT EXISTS task_relationships (
    id           UUID PRIMARY KEY,
    tenant_id    UUID NOT NULL,
    from_task_id UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    to_task_id   UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    type_key     TEXT NOT NULL,
    created_by   TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (from_task_id, to_task_id, type_key)
);
CREATE INDEX IF NOT EXISTS task_rel_to_idx ON task_relationships(to_task_id, type_key);

CREATE TABLE IF NOT EXISTS task_comments (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL,
    task_id     UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    parent_id   UUID REFERENCES task_comments(id) ON DELETE CASCADE,
    author_id   TEXT NOT NULL,
    author_type TEXT NOT NULL DEFAULT 'human',
    body        TEXT NOT NULL,
    internal    BOOLEAN NOT NULL DEFAULT FALSE,
    mentions    JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS task_comments_task_idx ON task_comments(task_id, created_at);

CREATE TABLE IF NOT EXISTS task_attachments (
    id           UUID PRIMARY KEY,
    tenant_id    UUID NOT NULL,
    task_id      UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    file_name    TEXT NOT NULL,
    content_type TEXT NOT NULL DEFAULT 'application/octet-stream',
    size_bytes   BIGINT NOT NULL DEFAULT 0,
    storage_key  TEXT NOT NULL,
    uploaded_by  TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS task_attachments_task_idx ON task_attachments(task_id);

---------------------------------------------------------------
-- Tag engine (PRD 14)
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS tag_categories (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL,
    key         TEXT NOT NULL,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, key)
);

CREATE TABLE IF NOT EXISTS tags (
    id           UUID PRIMARY KEY,
    tenant_id    UUID NOT NULL,
    workspace_id UUID REFERENCES workspaces(id) ON DELETE CASCADE,
    key          TEXT NOT NULL,
    name         TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    color        TEXT NOT NULL DEFAULT '',
    icon         TEXT NOT NULL DEFAULT '',
    category_key TEXT NOT NULL DEFAULT '',
    parent_key   TEXT,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, key)
);
CREATE INDEX IF NOT EXISTS tags_category_idx ON tags(tenant_id, category_key);

CREATE TABLE IF NOT EXISTS tag_bindings (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL,
    tag_key     TEXT NOT NULL,
    target_type TEXT NOT NULL, -- task | entity | hierarchy_node
    target_id   UUID NOT NULL,
    created_by  TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tag_key, target_type, target_id)
);
CREATE INDEX IF NOT EXISTS tag_bindings_target_idx ON tag_bindings(target_type, target_id);

---------------------------------------------------------------
-- Policy engine (PRD 17)
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS roles (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL,
    key         TEXT NOT NULL,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    permissions JSONB NOT NULL DEFAULT '[]'::jsonb,
    scope_type  TEXT NOT NULL DEFAULT '',
    scope_id    UUID,
    is_system   BOOLEAN NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, key)
);

CREATE TABLE IF NOT EXISTS policy_rules (
    id              UUID PRIMARY KEY,
    tenant_id       UUID NOT NULL,
    key             TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    effect          TEXT NOT NULL, -- allow | deny
    actions         JSONB NOT NULL DEFAULT '[]'::jsonb,
    resource_type   TEXT NOT NULL DEFAULT '',
    condition       TEXT NOT NULL,
    condition_field TEXT NOT NULL DEFAULT '',
    condition_value JSONB,
    priority        INT NOT NULL DEFAULT 100,
    enabled         BOOLEAN NOT NULL DEFAULT TRUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, key)
);

---------------------------------------------------------------
-- Agent engine (PRD 18)
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS agent_profiles (
    id                      UUID PRIMARY KEY, -- equals identity id
    tenant_id               UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    provider                TEXT NOT NULL DEFAULT '',
    model                   TEXT NOT NULL DEFAULT '',
    runtime                 TEXT NOT NULL DEFAULT '',
    capabilities            JSONB NOT NULL DEFAULT '[]'::jsonb,
    supported_tools         JSONB NOT NULL DEFAULT '[]'::jsonb,
    endpoint                TEXT NOT NULL DEFAULT '',
    status                  TEXT NOT NULL DEFAULT 'available',
    max_concurrent_tasks    INT NOT NULL DEFAULT 1,
    max_concurrent_executions INT NOT NULL DEFAULT 1,
    max_active_delegations  INT NOT NULL DEFAULT 2,
    active_tasks            INT NOT NULL DEFAULT 0,
    metadata                JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS agent_capabilities (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL,
    key         TEXT NOT NULL,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    UNIQUE (tenant_id, key)
);

CREATE TABLE IF NOT EXISTS agent_executions (
    id           UUID PRIMARY KEY,
    tenant_id    UUID NOT NULL,
    agent_id     UUID NOT NULL REFERENCES agent_profiles(id) ON DELETE CASCADE,
    task_id      UUID REFERENCES tasks(id) ON DELETE SET NULL,
    parent_id    UUID REFERENCES agent_executions(id) ON DELETE SET NULL,
    status       TEXT NOT NULL DEFAULT 'queued',
    input_refs   JSONB NOT NULL DEFAULT '[]'::jsonb,
    output_refs  JSONB NOT NULL DEFAULT '[]'::jsonb,
    error        TEXT NOT NULL DEFAULT '',
    token_usage  JSONB,
    cost_info    JSONB,
    logs         JSONB NOT NULL DEFAULT '[]'::jsonb,
    started_at   TIMESTAMPTZ,
    finished_at  TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS agent_exec_agent_idx ON agent_executions(tenant_id, agent_id, created_at DESC);
CREATE INDEX IF NOT EXISTS agent_exec_task_idx ON agent_executions(task_id);

CREATE TABLE IF NOT EXISTS agent_delegations (
    id                  UUID PRIMARY KEY,
    tenant_id           UUID NOT NULL,
    coordinator_agent_id UUID NOT NULL REFERENCES agent_profiles(id) ON DELETE CASCADE,
    delegate_agent_id   UUID NOT NULL REFERENCES agent_profiles(id) ON DELETE CASCADE,
    task_id             UUID REFERENCES tasks(id) ON DELETE SET NULL,
    parent_execution_id UUID,
    execution_id        UUID,
    status              TEXT NOT NULL DEFAULT 'queued',
    note                TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS agent_deleg_coord_idx ON agent_delegations(coordinator_agent_id, created_at DESC);

---------------------------------------------------------------
-- Automation engine (PRD 22)
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS automation_definitions (
    id               UUID PRIMARY KEY,
    tenant_id        UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    workspace_id     UUID REFERENCES workspaces(id) ON DELETE CASCADE,
    key              TEXT NOT NULL,
    name             TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    enabled          BOOLEAN NOT NULL DEFAULT TRUE,
    trigger          JSONB NOT NULL,
    conditions       JSONB NOT NULL DEFAULT '[]'::jsonb,
    actions          JSONB NOT NULL DEFAULT '[]'::jsonb,
    execution_policy JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_by       TEXT NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, key)
);

CREATE TABLE IF NOT EXISTS automation_runs (
    id            UUID PRIMARY KEY,
    tenant_id     UUID NOT NULL,
    automation_id UUID NOT NULL REFERENCES automation_definitions(id) ON DELETE CASCADE,
    trigger_event TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'running',
    actions_run   INT NOT NULL DEFAULT 0,
    error         TEXT NOT NULL DEFAULT '',
    started_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at   TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS automation_runs_idx ON automation_runs(automation_id, started_at DESC);

---------------------------------------------------------------
-- Events, notifications (PRD 21, 23)
---------------------------------------------------------------
-- Transactional outbox + persistent event log (supports replay, PRD 21.3).
CREATE TABLE IF NOT EXISTS domain_events (
    seq            BIGSERIAL PRIMARY KEY,
    id             UUID NOT NULL,
    tenant_id      UUID NOT NULL,
    workspace_id   UUID,
    type           TEXT NOT NULL,
    aggregate_type TEXT NOT NULL,
    aggregate_id   TEXT NOT NULL,
    actor_type     TEXT NOT NULL DEFAULT 'system',
    actor_id       TEXT NOT NULL DEFAULT 'system',
    payload        JSONB NOT NULL DEFAULT '{}'::jsonb,
    occurred_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at   TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS domain_events_unpublished_idx ON domain_events(seq) WHERE published_at IS NULL;
CREATE INDEX IF NOT EXISTS domain_events_tenant_idx ON domain_events(tenant_id, occurred_at DESC);

CREATE TABLE IF NOT EXISTS event_subscriptions (
    id              UUID PRIMARY KEY,
    tenant_id       UUID NOT NULL,
    subscriber_type TEXT NOT NULL, -- identity | mcp_session
    subscriber_id   TEXT NOT NULL,
    resource_type   TEXT NOT NULL, -- board | task | project | agent_execution
    resource_id     TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (subscriber_type, subscriber_id, resource_type, resource_id)
);

CREATE TABLE IF NOT EXISTS notifications (
    id            UUID PRIMARY KEY,
    tenant_id     UUID NOT NULL,
    recipient_id  UUID NOT NULL,
    channel       TEXT NOT NULL DEFAULT 'in_app',
    type          TEXT NOT NULL,
    title         TEXT NOT NULL,
    body          TEXT NOT NULL DEFAULT '',
    resource_type TEXT NOT NULL DEFAULT '',
    resource_id   TEXT NOT NULL DEFAULT '',
    read          BOOLEAN NOT NULL DEFAULT FALSE,
    read_at       TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS notifications_recipient_idx ON notifications(tenant_id, recipient_id, created_at DESC);

CREATE TABLE IF NOT EXISTS notification_rules (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL,
    owner_id    UUID NOT NULL,
    event_types JSONB NOT NULL DEFAULT '[]'::jsonb,
    channels    JSONB NOT NULL DEFAULT '["in_app"]'::jsonb,
    enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS webhook_endpoints (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL,
    url         TEXT NOT NULL,
    secret_hash TEXT NOT NULL DEFAULT '',
    events      JSONB NOT NULL DEFAULT '[]'::jsonb,
    active      BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

---------------------------------------------------------------
-- Audit engine (PRD 24) - immutable, append-only
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS audit_events (
    id             UUID PRIMARY KEY,
    tenant_id      UUID NOT NULL,
    workspace_id   UUID,
    actor_type     TEXT NOT NULL,
    actor_id       TEXT NOT NULL,
    action         TEXT NOT NULL,
    resource_type  TEXT NOT NULL,
    resource_id    TEXT NOT NULL DEFAULT '',
    before         JSONB,
    after          JSONB,
    correlation_id TEXT NOT NULL DEFAULT '',
    source         TEXT NOT NULL DEFAULT 'rest',
    ip             TEXT NOT NULL DEFAULT '',
    at             TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS audit_events_tenant_idx ON audit_events(tenant_id, at DESC);
CREATE INDEX IF NOT EXISTS audit_events_resource_idx ON audit_events(resource_type, resource_id, at DESC);
CREATE INDEX IF NOT EXISTS audit_events_actor_idx ON audit_events(actor_id, at DESC);

---------------------------------------------------------------
-- MCP session and invocation records (PRD 19, 24)
---------------------------------------------------------------
CREATE TABLE IF NOT EXISTS mcp_sessions (
    id           UUID PRIMARY KEY,
    tenant_id    UUID NOT NULL,
    identity_id  TEXT NOT NULL,
    transport    TEXT NOT NULL, -- stdio | http
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ,
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS mcp_tool_invocations (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL,
    identity_id TEXT NOT NULL,
    session_id  TEXT NOT NULL DEFAULT '',
    tool        TEXT NOT NULL,
    input       JSONB NOT NULL DEFAULT '{}'::jsonb,
    status      TEXT NOT NULL DEFAULT 'ok',
    error       TEXT NOT NULL DEFAULT '',
    duration_ms INT NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS mcp_tool_inv_idx ON mcp_tool_invocations(tenant_id, created_at DESC);

CREATE TABLE IF NOT EXISTS mcp_resource_access (
    id          UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL,
    identity_id TEXT NOT NULL,
    session_id  TEXT NOT NULL DEFAULT '',
    uri         TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'ok',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

COMMIT;
