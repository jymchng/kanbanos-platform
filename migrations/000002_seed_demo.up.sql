-- Demo seed data (PRD 31.4 scenarios A and B).
-- Tenant 1 "Acme Software": Federation → Organization → Department → Team → Project → Board
-- Tenant 2 "Helix Research": Program → Laboratory → Experiment → Dataset → Analysis → Workboard
-- Idempotent: safe to re-apply.
-- Demo passwords: users use "password123"; agent tokens are listed below.

BEGIN;

---------------------------------------------------------------
-- Tenant 1: Acme Software
---------------------------------------------------------------
INSERT INTO tenants (id, name, slug, description, status, config, created_at, updated_at) VALUES
('a0000000-0000-4000-8000-000000000001', 'Acme Software', 'acme',
 'Software organization demonstrating the conventional hierarchy.', 'active',
 '{"terminology": {"task": "Task", "board": "Board", "project": "Project"}, "locale": "en", "timezone": "UTC"}',
 '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO workspaces (id, tenant_id, name, slug, description, created_at, updated_at) VALUES
('b0000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001',
 'Engineering', 'engineering', 'Product engineering workspace.',
 '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

-- Human identities (password: password123)
INSERT INTO identities (id, tenant_id, type, username, display_name, email, description, status, created_at, updated_at) VALUES
('a1000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'human', 'alice', 'Alice Admin', 'alice@acme.example', 'Tenant administrator', 'active', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('a1000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'human', 'bob', 'Bob Builder', 'bob@acme.example', 'Engineer', 'active', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('a1000000-0000-4000-8000-000000000003', 'a0000000-0000-4000-8000-000000000001', 'human', 'carol', 'Carol Checker', 'carol@acme.example', 'Stakeholder / viewer', 'active', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO credentials (id, tenant_id, identity_id, type, name, prefix, secret_hash, status, created_at) VALUES
('c1000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'a1000000-0000-4000-8000-000000000001', 'password', 'login password', 'pw_alice', 'pbkdf2_sha256$120000$JMmrEEN9/aJVG1srJggGSA$pOjd4Z3bW0RIpurfaSVX9ffcwTwTMQ+TKal9LJNvSLo', 'active', '2026-01-05T09:00:00Z'),
('c1000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'a1000000-0000-4000-8000-000000000002', 'password', 'login password', 'pw_bob', 'pbkdf2_sha256$120000$JMmrEEN9/aJVG1srJggGSA$pOjd4Z3bW0RIpurfaSVX9ffcwTwTMQ+TKal9LJNvSLo', 'active', '2026-01-05T09:00:00Z'),
('c1000000-0000-4000-8000-000000000003', 'a0000000-0000-4000-8000-000000000001', 'a1000000-0000-4000-8000-000000000003', 'password', 'login password', 'pw_carol', 'pbkdf2_sha256$120000$JMmrEEN9/aJVG1srJggGSA$pOjd4Z3bW0RIpurfaSVX9ffcwTwTMQ+TKal9LJNvSLo', 'active', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

-- Agent identities: atlas (backend/code-review) and scout (research)
INSERT INTO identities (id, tenant_id, type, username, display_name, email, description, status, created_at, updated_at) VALUES
('a2000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'agent', 'atlas', 'Atlas', '', 'Implementation and code-review agent (Anthropic Claude, headless runtime).', 'active', '2026-01-06T09:00:00Z', '2026-01-06T09:00:00Z'),
('a2000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'agent', 'scout', 'Scout', '', 'Research and data-analysis agent (OpenAI GPT, headless runtime).', 'active', '2026-01-06T09:00:00Z', '2026-01-06T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO credentials (id, tenant_id, identity_id, type, name, prefix, secret_hash, status, created_at) VALUES
('c1000000-0000-4000-8000-000000000011', 'a0000000-0000-4000-8000-000000000001', 'a2000000-0000-4000-8000-000000000001', 'agent_token', 'atlas agent token', 'ak_atlas01', 'pbkdf2_sha256$120000$7zBnEk2RoYGbBc+bJhc9Vg$FEh+uW8nm0cddUY806r353st9fMGmkxysk7c504dd40', 'active', '2026-01-06T09:00:00Z'),
('c1000000-0000-4000-8000-000000000012', 'a0000000-0000-4000-8000-000000000001', 'a2000000-0000-4000-8000-000000000002', 'agent_token', 'scout agent token', 'ak_scout01', 'pbkdf2_sha256$120000$dr6S4+a6kNiJc4U3/KZzkQ$E9iyvG6rJsXNo7AHEm8x8AQobwGvZzZh9GOFnNzlUew', 'active', '2026-01-06T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO agent_profiles (id, tenant_id, provider, model, runtime, capabilities, supported_tools, endpoint, status, max_concurrent_tasks, max_concurrent_executions, max_active_delegations, created_at, updated_at) VALUES
('a2000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'anthropic', 'claude-sonnet', 'headless-cli',
 '["backend-development","code-review","testing"]', '["mcp:kanbanos"]', '', 'available', 3, 3, 2, '2026-01-06T09:00:00Z', '2026-01-06T09:00:00Z'),
('a2000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'openai', 'gpt-5', 'headless-cli',
 '["research","data-analysis","documentation"]', '["mcp:kanbanos"]', '', 'available', 2, 2, 1, '2026-01-06T09:00:00Z', '2026-01-06T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO agent_capabilities (id, tenant_id, key, name, description) VALUES
('c9000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'backend-development', 'Backend Development', 'Implements server-side features.'),
('c9000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'code-review', 'Code Review', 'Reviews code changes against criteria.'),
('c9000000-0000-4000-8000-000000000003', 'a0000000-0000-4000-8000-000000000001', 'testing', 'Testing', 'Writes and runs tests.'),
('c9000000-0000-4000-8000-000000000004', 'a0000000-0000-4000-8000-000000000001', 'research', 'Research', 'Investigates and summarizes topics.'),
('c9000000-0000-4000-8000-000000000005', 'a0000000-0000-4000-8000-000000000001', 'data-analysis', 'Data Analysis', 'Analyzes datasets.'),
('c9000000-0000-4000-8000-000000000006', 'a0000000-0000-4000-8000-000000000001', 'documentation', 'Documentation', 'Writes documentation.')
ON CONFLICT (id) DO NOTHING;

-- Roles (system)
INSERT INTO roles (id, tenant_id, key, name, description, permissions, is_system, created_at) VALUES
('f0000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'tenant_admin', 'Tenant Administrator', 'Full control of the tenant.',
 '["view","create","edit","delete","archive","restore","assign","move","comment","attach","transition","configure","manage_permissions","execute_automation","delegate","approve","execute","claim"]', TRUE, '2026-01-05T09:00:00Z'),
('f0000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'workspace_admin', 'Workspace Administrator', 'Manages a workspace.',
 '["view","create","edit","delete","archive","restore","assign","move","comment","attach","transition","configure","manage_permissions","delegate","approve","execute","claim"]', TRUE, '2026-01-05T09:00:00Z'),
('f0000000-0000-4000-8000-000000000003', 'a0000000-0000-4000-8000-000000000001', 'member', 'Member', 'Works on tasks.',
 '["view","create","edit","assign","move","comment","attach","transition"]', TRUE, '2026-01-05T09:00:00Z'),
('f0000000-0000-4000-8000-000000000004', 'a0000000-0000-4000-8000-000000000001', 'viewer', 'Viewer', 'Read-only access.',
 '["view"]', TRUE, '2026-01-05T09:00:00Z'),
('f0000000-0000-4000-8000-000000000005', 'a0000000-0000-4000-8000-000000000001', 'agent_worker', 'Agent Worker', 'Autonomous work within scope.',
 '["view","claim","transition","comment","attach","execute"]', TRUE, '2026-01-05T09:00:00Z'),
('f0000000-0000-4000-8000-000000000006', 'a0000000-0000-4000-8000-000000000001', 'agent_coordinator', 'Agent Coordinator', 'Coordinates other agents.',
 '["view","claim","transition","comment","attach","execute","delegate","assign"]', TRUE, '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

-- Memberships
INSERT INTO memberships (id, tenant_id, workspace_id, identity_id, resource_type, resource_id, role_keys, created_at) VALUES
('e1000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', NULL, 'a1000000-0000-4000-8000-000000000001', 'tenant', NULL, '["tenant_admin"]', '2026-01-05T09:00:00Z'),
('e1000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', NULL, 'a1000000-0000-4000-8000-000000000002', 'tenant', NULL, '["member"]', '2026-01-05T09:00:00Z'),
('e1000000-0000-4000-8000-000000000003', 'a0000000-0000-4000-8000-000000000001', NULL, 'a1000000-0000-4000-8000-000000000003', 'tenant', NULL, '["viewer"]', '2026-01-05T09:00:00Z'),
('e1000000-0000-4000-8000-000000000004', 'a0000000-0000-4000-8000-000000000001', NULL, 'a2000000-0000-4000-8000-000000000001', 'tenant', NULL, '["agent_worker"]', '2026-01-06T09:00:00Z'),
('e1000000-0000-4000-8000-000000000005', 'a0000000-0000-4000-8000-000000000001', NULL, 'a2000000-0000-4000-8000-000000000002', 'tenant', NULL, '["agent_worker"]', '2026-01-06T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

-- Atlas additionally has project-scoped membership (PRD 16.2)
INSERT INTO memberships (id, tenant_id, workspace_id, identity_id, resource_type, resource_id, role_keys, created_at) VALUES
('e1000000-0000-4000-8000-000000000006', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'a2000000-0000-4000-8000-000000000001', 'hierarchy_node', 'd0000000-0000-4000-8000-000000000006', '["agent_worker","agent_coordinator"]', '2026-01-06T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

-- Hierarchy schema configuration (published v1)
INSERT INTO configuration_definitions (id, tenant_id, workspace_id, domain, key, name, description, scope_type, latest_version, status, created_by, created_at, updated_at) VALUES
('c0000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'hierarchy_schema', 'engineering_org', 'Engineering Organization', 'Federation → Organization → Department → Team → Project → Board', 'workspace', 1, 'published', 'alice', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO configuration_versions (id, definition_id, tenant_id, version, status, document, change_summary, created_by, created_at, published_by, published_at) VALUES
('c5000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 1, 'published',
 '{"name":"Engineering Organization","description":"Conventional software org hierarchy.","node_types":[{"key":"federation","label":"Federation","label_plural":"Federations","is_container":true,"is_board":false},{"key":"organization","label":"Organization","label_plural":"Organizations","is_container":true,"is_board":false},{"key":"department","label":"Department","label_plural":"Departments","is_container":true,"is_board":false},{"key":"team","label":"Team","label_plural":"Teams","is_container":true,"is_board":false},{"key":"project","label":"Project","label_plural":"Projects","is_container":true,"is_board":false},{"key":"board","label":"Board","label_plural":"Boards","is_container":false,"is_board":true}],"relationships":[{"parent":"federation","child":"organization"},{"parent":"organization","child":"department"},{"parent":"department","child":"team"},{"parent":"team","child":"project"},{"parent":"project","child":"board"}]}',
 'Initial engineering hierarchy.', 'alice', '2026-01-05T09:00:00Z', 'alice', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO hierarchy_node_types (id, tenant_id, schema_id, key, label_singular, label_plural, description, icon, color, is_container, is_board, sort_order, active) VALUES
('c6000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'federation', 'Federation', 'Federations', '', 'globe', '#6366f1', TRUE, FALSE, 1, TRUE),
('c6000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'organization', 'Organization', 'Organizations', '', 'building', '#6366f1', TRUE, FALSE, 2, TRUE),
('c6000000-0000-4000-8000-000000000003', 'a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'department', 'Department', 'Departments', '', 'layers', '#0ea5e9', TRUE, FALSE, 3, TRUE),
('c6000000-0000-4000-8000-000000000004', 'a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'team', 'Team', 'Teams', '', 'users', '#0ea5e9', TRUE, FALSE, 4, TRUE),
('c6000000-0000-4000-8000-000000000005', 'a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'project', 'Project', 'Projects', '', 'folder', '#22c55e', TRUE, FALSE, 5, TRUE),
('c6000000-0000-4000-8000-000000000006', 'a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'board', 'Board', 'Boards', '', 'kanban', '#f59e0b', FALSE, TRUE, 6, TRUE)
ON CONFLICT (id) DO NOTHING;

INSERT INTO hierarchy_relationship_rules (id, tenant_id, schema_id, parent_key, child_key, required, ordered) VALUES
('c7000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'federation', 'organization', TRUE, FALSE),
('c7000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'organization', 'department', TRUE, FALSE),
('c7000000-0000-4000-8000-000000000003', 'a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'department', 'team', TRUE, FALSE),
('c7000000-0000-4000-8000-000000000004', 'a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'team', 'project', FALSE, FALSE),
('c7000000-0000-4000-8000-000000000005', 'a0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'project', 'board', FALSE, FALSE)
ON CONFLICT (id) DO NOTHING;

-- Hierarchy nodes
INSERT INTO hierarchy_nodes (id, tenant_id, workspace_id, schema_id, node_type_key, parent_id, name, description, metadata, path, depth, position, created_by, created_at, updated_at) VALUES
('d0000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'federation', NULL, 'Acme Federation', 'Root federation.', '{}', '/d0000000-0000-4000-8000-000000000001/', 0, 0, 'alice', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('d0000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'organization', 'd0000000-0000-4000-8000-000000000001', 'Acme Software Corp', '', '{}', '/d0000000-0000-4000-8000-000000000001/d0000000-0000-4000-8000-000000000002/', 1, 0, 'alice', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('d0000000-0000-4000-8000-000000000003', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'department', 'd0000000-0000-4000-8000-000000000002', 'Engineering', '', '{}', '/d0000000-0000-4000-8000-000000000001/d0000000-0000-4000-8000-000000000002/d0000000-0000-4000-8000-000000000003/', 2, 0, 'alice', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('d0000000-0000-4000-8000-000000000004', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'team', 'd0000000-0000-4000-8000-000000000003', 'Platform Team', '', '{}', '/d0000000-0000-4000-8000-000000000001/d0000000-0000-4000-8000-000000000002/d0000000-0000-4000-8000-000000000003/d0000000-0000-4000-8000-000000000004/', 3, 0, 'alice', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('d0000000-0000-4000-8000-000000000005', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'team', 'd0000000-0000-4000-8000-000000000003', 'Product Team', '', '{}', '/d0000000-0000-4000-8000-000000000001/d0000000-0000-4000-8000-000000000002/d0000000-0000-4000-8000-000000000003/d0000000-0000-4000-8000-000000000005/', 3, 1, 'alice', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('d0000000-0000-4000-8000-000000000006', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'project', 'd0000000-0000-4000-8000-000000000004', 'Orchestrator Platform', 'The KanbanOS platform project.', '{}', '/d0000000-0000-4000-8000-000000000001/d0000000-0000-4000-8000-000000000002/d0000000-0000-4000-8000-000000000003/d0000000-0000-4000-8000-000000000004/d0000000-0000-4000-8000-000000000006/', 4, 0, 'alice', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('d0000000-0000-4000-8000-000000000007', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'project', 'd0000000-0000-4000-8000-000000000005', 'Website Revamp', '', '{}', '/d0000000-0000-4000-8000-000000000001/d0000000-0000-4000-8000-000000000002/d0000000-0000-4000-8000-000000000003/d0000000-0000-4000-8000-000000000005/d0000000-0000-4000-8000-000000000007/', 4, 0, 'alice', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('d0000000-0000-4000-8000-000000000008', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'c0000000-0000-4000-8000-000000000001', 'board', 'd0000000-0000-4000-8000-000000000006', 'Engineering Kanban', 'Primary engineering board.', '{}', '/d0000000-0000-4000-8000-000000000001/d0000000-0000-4000-8000-000000000002/d0000000-0000-4000-8000-000000000003/d0000000-0000-4000-8000-000000000004/d0000000-0000-4000-8000-000000000006/d0000000-0000-4000-8000-000000000008/', 5, 0, 'alice', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

-- Workflow configuration (published v1)
INSERT INTO configuration_definitions (id, tenant_id, workspace_id, domain, key, name, description, scope_type, latest_version, status, created_by, created_at, updated_at) VALUES
('c0000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'workflow', 'software_dev', 'Software Development', 'Backlog → Ready → Implementation → Review → Testing → Completed, with Blocked branch.', 'workspace', 1, 'published', 'alice', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO configuration_versions (id, definition_id, tenant_id, version, status, document, change_summary, created_by, created_at, published_by, published_at) VALUES
('c5000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 1, 'published',
 '{"name":"Software Development","description":"Standard software development flow.","initial_state":"backlog","states":[{"key":"backlog","label":"Backlog","category":"open","color":"#94a3b8","is_initial":true,"sort_order":0},{"key":"ready","label":"Ready","category":"open","color":"#0ea5e9","sort_order":1},{"key":"implementation","label":"Implementation","category":"active","color":"#f59e0b","sort_order":2},{"key":"review","label":"Code Review","category":"active","color":"#8b5cf6","sort_order":3},{"key":"testing","label":"Testing","category":"active","color":"#06b6d4","sort_order":4},{"key":"blocked","label":"Blocked","category":"active","color":"#ef4444","sort_order":5},{"key":"completed","label":"Completed","category":"done","color":"#22c55e","is_terminal":true,"sort_order":6}],"transitions":[{"key":"ready_it","from":"backlog","to":"ready","label":"Ready"},{"key":"start_impl","from":"ready","to":"implementation","label":"Start Implementation"},{"key":"submit_review","from":"implementation","to":"review","label":"Submit for Review","guards":[{"type":"field_exists","field":"pr_url"}]},{"key":"rework","from":"review","to":"implementation","label":"Request Changes"},{"key":"send_test","from":"review","to":"testing","label":"Send to Testing"},{"key":"block","from":"implementation","to":"blocked","label":"Block"},{"key":"unblock","from":"blocked","to":"implementation","label":"Unblock"},{"key":"complete","from":"testing","to":"completed","label":"Complete"}]}',
 'Initial software development workflow.', 'alice', '2026-01-05T09:00:00Z', 'alice', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO workflow_definitions (id, tenant_id, key, version, document, published_by, published_at, created_at) VALUES
('c0000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'software_dev', 1,
 '{"name":"Software Development","description":"Standard software development flow.","initial_state":"backlog","states":[{"key":"backlog","label":"Backlog","category":"open","color":"#94a3b8","is_initial":true,"sort_order":0},{"key":"ready","label":"Ready","category":"open","color":"#0ea5e9","sort_order":1},{"key":"implementation","label":"Implementation","category":"active","color":"#f59e0b","sort_order":2},{"key":"review","label":"Code Review","category":"active","color":"#8b5cf6","sort_order":3},{"key":"testing","label":"Testing","category":"active","color":"#06b6d4","sort_order":4},{"key":"blocked","label":"Blocked","category":"active","color":"#ef4444","sort_order":5},{"key":"completed","label":"Completed","category":"done","color":"#22c55e","is_terminal":true,"sort_order":6}],"transitions":[{"key":"ready_it","from":"backlog","to":"ready","label":"Ready"},{"key":"start_impl","from":"ready","to":"implementation","label":"Start Implementation"},{"key":"submit_review","from":"implementation","to":"review","label":"Submit for Review","guards":[{"type":"field_exists","field":"pr_url"}]},{"key":"rework","from":"review","to":"implementation","label":"Request Changes"},{"key":"send_test","from":"review","to":"testing","label":"Send to Testing"},{"key":"block","from":"implementation","to":"blocked","label":"Block"},{"key":"unblock","from":"blocked","to":"implementation","label":"Unblock"},{"key":"complete","from":"testing","to":"completed","label":"Complete"}]}',
 'alice', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id, version) DO NOTHING;

-- Task types
INSERT INTO task_type_definitions (id, tenant_id, workspace_id, key, name, description, icon, color, workflow_key, required_capabilities, allow_children, attribute_schema, sort_order, active, created_at, updated_at) VALUES
('c8000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'task', 'Task', 'General unit of work.', 'square-check', '#64748b', 'software_dev', NULL, TRUE,
 '[{"key":"pr_url","label":"Pull Request URL","type":"url","required":false},{"key":"acceptance_criteria","label":"Acceptance Criteria","type":"long_text","required":false}]', 0, TRUE, '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('c8000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'bug', 'Bug', 'Defect report.', 'bug', '#ef4444', 'software_dev', NULL, TRUE,
 '[{"key":"severity","label":"Severity","type":"single_select","required":true,"options":[{"value":"critical","label":"Critical"},{"value":"major","label":"Major"},{"value":"minor","label":"Minor"}]},{"key":"pr_url","label":"Pull Request URL","type":"url","required":false}]', 1, TRUE, '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('c8000000-0000-4000-8000-000000000003', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'feature', 'Feature', 'New capability.', 'sparkles', '#8b5cf6', 'software_dev', NULL, TRUE,
 '[{"key":"pr_url","label":"Pull Request URL","type":"url","required":false},{"key":"acceptance_criteria","label":"Acceptance Criteria","type":"long_text","required":false}]', 2, TRUE, '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('c8000000-0000-4000-8000-000000000004', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'agent_execution', 'Agent Execution', 'Work executed by an AI agent.', 'bot', '#10b981', 'software_dev', '["backend-development"]', FALSE,
 '[{"key":"objective","label":"Objective","type":"long_text","required":true},{"key":"pr_url","label":"Pull Request URL","type":"url","required":false}]', 3, TRUE, '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

-- Board
INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, description, icon, color, type_key, workflow_key, task_types, owner_node_id, columns, swimlanes, wip, default_view, allowed_views, card_fields, created_by, created_at, updated_at) VALUES
('e0000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'eng-kanban', 'Engineering Kanban', 'Primary engineering board for the Orchestrator Platform.', 'kanban', '#6366f1', 'kanban', 'software_dev',
 '["task","bug","feature","agent_execution"]', 'd0000000-0000-4000-8000-000000000008',
 '[{"key":"backlog","label":"Backlog","state_keys":["backlog"],"position":0,"color":"#94a3b8"},{"key":"ready","label":"Ready","state_keys":["ready"],"position":1,"color":"#0ea5e9"},{"key":"in_progress","label":"In Progress","state_keys":["implementation"],"position":2,"wip_limit":4,"color":"#f59e0b"},{"key":"review","label":"Review","state_keys":["review"],"position":3,"wip_limit":3,"color":"#8b5cf6"},{"key":"testing","label":"Testing","state_keys":["testing"],"position":4,"color":"#06b6d4"},{"key":"done","label":"Done","state_keys":["completed"],"position":5,"color":"#22c55e"}]',
 '{"mode":"none"}',
 '{"behavior":"warn","notify":true}',
 'kanban', '["kanban","table","list"]', '["title","type_key","priority","assignee_ids","due_date"]',
 'alice', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO workspace_sequences (workspace_id, next_number) VALUES
('b0000000-0000-4000-8000-000000000001', 9)
ON CONFLICT (workspace_id) DO NOTHING;

-- Tasks across workflow states
INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, description, workflow_key, workflow_version, state_key, priority, assignee_ids, reporter_id, creator_id, board_id, node_id, due_date, attributes, tags, version, created_at, updated_at) VALUES
('d1000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 1, 'feature', 'Implement MCP tool registry', 'Expose typed MCP tools for tasks, boards, and hierarchy.', 'software_dev', 1, 'review', 'high', '["a1000000-0000-4000-8000-000000000001"]', 'alice', 'alice', 'e0000000-0000-4000-8000-000000000001', 'd0000000-0000-4000-8000-000000000006', NULL,
 '{"pr_url":"https://git.acme.example/pr/101","acceptance_criteria":"All catalogue tools registered with schemas"}', '["go","mcp"]', 3, '2026-01-07T09:00:00Z', '2026-01-09T10:00:00Z'),
('d1000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 2, 'bug', 'Fix hierarchy path rewrite on reparent', 'Subtree paths must be rewritten atomically on move.', 'software_dev', 1, 'implementation', 'critical', '["a1000000-0000-4000-8000-000000000002"]', 'bob', 'alice', 'e0000000-0000-4000-8000-000000000001', 'd0000000-0000-4000-8000-000000000006', '2026-01-20T17:00:00Z',
 '{"severity":"critical"}', '["go"]', 2, '2026-01-07T09:30:00Z', '2026-01-08T11:00:00Z'),
('d1000000-0000-4000-8000-000000000003', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 3, 'task', 'Design workflow designer UX', 'Visual editor for states and transitions.', 'software_dev', 1, 'backlog', 'medium', '[]', 'alice', 'alice', 'e0000000-0000-4000-8000-000000000001', 'd0000000-0000-4000-8000-000000000006', NULL, '{}', '["react"]', 1, '2026-01-07T10:00:00Z', '2026-01-07T10:00:00Z'),
('d1000000-0000-4000-8000-000000000004', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 4, 'feature', 'Add WIP limit enforcement', 'Column-level WIP limits with warn/block behaviors.', 'software_dev', 1, 'ready', 'high', '[]', 'bob', 'bob', 'e0000000-0000-4000-8000-000000000001', 'd0000000-0000-4000-8000-000000000006', '2026-01-25T17:00:00Z', '{}', '[]', 1, '2026-01-08T09:00:00Z', '2026-01-08T09:00:00Z'),
('d1000000-0000-4000-8000-000000000005', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 5, 'task', 'Set up CI pipeline', 'GitHub Actions for go build/test and web typecheck.', 'software_dev', 1, 'testing', 'medium', '["a1000000-0000-4000-8000-000000000001"]', 'alice', 'alice', 'e0000000-0000-4000-8000-000000000001', 'd0000000-0000-4000-8000-000000000006', NULL,
 '{"pr_url":"https://git.acme.example/pr/99"}', '[]', 2, '2026-01-06T09:00:00Z', '2026-01-09T09:00:00Z'),
('d1000000-0000-4000-8000-000000000006', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 6, 'task', 'Migrate auth to JWT', 'HS256 tokens with credential revocation checks.', 'software_dev', 1, 'completed', 'high', '["a1000000-0000-4000-8000-000000000002"]', 'alice', 'alice', 'e0000000-0000-4000-8000-000000000001', 'd0000000-0000-4000-8000-000000000006', NULL, '{}', '["go"]', 4, '2026-01-05T10:00:00Z', '2026-01-10T09:00:00Z'),
('d1000000-0000-4000-8000-000000000007', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 7, 'task', 'Agent onboarding guide', 'Document how agents connect via MCP stdio and HTTP.', 'software_dev', 1, 'backlog', 'low', '[]', 'alice', 'alice', 'e0000000-0000-4000-8000-000000000001', 'd0000000-0000-4000-8000-000000000006', NULL, '{}', '["docs"]', 1, '2026-01-09T09:00:00Z', '2026-01-09T09:00:00Z'),
('d1000000-0000-4000-8000-000000000008', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 8, 'agent_execution', 'Research vector search for task matching', 'Investigate pgvector vs external search for capability matching.', 'software_dev', 1, 'ready', 'medium', '["a2000000-0000-4000-8000-000000000002"]', 'alice', 'alice', 'e0000000-0000-4000-8000-000000000001', 'd0000000-0000-4000-8000-000000000006', '2026-01-30T17:00:00Z',
 '{"objective":"Compare pgvector, Meilisearch, and OpenSearch for task similarity matching."}', '["research"]', 1, '2026-01-09T10:00:00Z', '2026-01-09T10:00:00Z')
ON CONFLICT (id) DO NOTHING;

-- Workflow instances for the seeded tasks
INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state, entered_at) VALUES
('d3000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'software_dev', 1, 'd1000000-0000-4000-8000-000000000001', 'review', '2026-01-09T10:00:00Z'),
('d3000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'software_dev', 1, 'd1000000-0000-4000-8000-000000000002', 'implementation', '2026-01-08T11:00:00Z'),
('d3000000-0000-4000-8000-000000000003', 'a0000000-0000-4000-8000-000000000001', 'software_dev', 1, 'd1000000-0000-4000-8000-000000000003', 'backlog', '2026-01-07T10:00:00Z'),
('d3000000-0000-4000-8000-000000000004', 'a0000000-0000-4000-8000-000000000001', 'software_dev', 1, 'd1000000-0000-4000-8000-000000000004', 'ready', '2026-01-08T09:00:00Z'),
('d3000000-0000-4000-8000-000000000005', 'a0000000-0000-4000-8000-000000000001', 'software_dev', 1, 'd1000000-0000-4000-8000-000000000005', 'testing', '2026-01-09T09:00:00Z'),
('d3000000-0000-4000-8000-000000000006', 'a0000000-0000-4000-8000-000000000001', 'software_dev', 1, 'd1000000-0000-4000-8000-000000000006', 'completed', '2026-01-10T09:00:00Z'),
('d3000000-0000-4000-8000-000000000007', 'a0000000-0000-4000-8000-000000000001', 'software_dev', 1, 'd1000000-0000-4000-8000-000000000007', 'backlog', '2026-01-09T09:00:00Z'),
('d3000000-0000-4000-8000-000000000008', 'a0000000-0000-4000-8000-000000000001', 'software_dev', 1, 'd1000000-0000-4000-8000-000000000008', 'ready', '2026-01-09T10:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO task_comments (id, tenant_id, task_id, author_id, author_type, body, internal, mentions, created_at, updated_at) VALUES
('d2000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'd1000000-0000-4000-8000-000000000001', 'a1000000-0000-4000-8000-000000000002', 'human', 'PR is up. The tool catalogue is generated from the registry, ready for review.', FALSE, '[]', '2026-01-09T11:00:00Z', '2026-01-09T11:00:00Z'),
('d2000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'd1000000-0000-4000-8000-000000000002', 'a2000000-0000-4000-8000-000000000001', 'agent', 'Reproduced the path corruption with a three-level move. Root cause: sibling path prefix collision during rewrite.', FALSE, '[]', '2026-01-08T12:00:00Z', '2026-01-08T12:00:00Z')
ON CONFLICT (id) DO NOTHING;

-- Tags
INSERT INTO tag_categories (id, tenant_id, key, name, description, created_at) VALUES
('c9100000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'technology', 'Technology', 'Technology labels.', '2026-01-05T09:00:00Z'),
('c9100000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'signals', 'Signals', 'Work signals such as urgent or blocked.', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO tags (id, tenant_id, workspace_id, key, name, description, color, category_key, created_at) VALUES
('c9200000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'go', 'Go', 'Go language work.', '#3b82f6', 'technology', '2026-01-05T09:00:00Z'),
('c9200000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'react', 'React', 'Frontend work.', '#06b6d4', 'technology', '2026-01-05T09:00:00Z'),
('c9200000-0000-4000-8000-000000000003', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'mcp', 'MCP', 'Model Context Protocol.', '#8b5cf6', 'technology', '2026-01-05T09:00:00Z'),
('c9200000-0000-4000-8000-000000000004', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'docs', 'Docs', 'Documentation.', '#64748b', 'technology', '2026-01-05T09:00:00Z'),
('c9200000-0000-4000-8000-000000000005', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'research', 'Research', 'Research work.', '#f59e0b', 'signals', '2026-01-05T09:00:00Z'),
('c9200000-0000-4000-8000-000000000006', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'blocked', 'Blocked', 'Work currently blocked.', '#ef4444', 'signals', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

-- Automation example (PRD 22.1): notify and tag when a task transitions to blocked
INSERT INTO automation_definitions (id, tenant_id, workspace_id, key, name, description, enabled, trigger, conditions, actions, execution_policy, created_by, created_at, updated_at) VALUES
('c4000000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'b0000000-0000-4000-8000-000000000001', 'notify-on-blocked', 'Notify when a task is blocked', 'Adds the blocked tag and notifies assignees when a task moves to Blocked.', TRUE,
 '{"type":"workflow_transition"}',
 '[{"type":"field","field":"to_state","op":"equals","value":"\"blocked\""}]',
 '[{"type":"add_tag","config":{"tag_key":"blocked"}},{"type":"send_notification","config":{"title":"Task blocked","recipients":"assignees"}}]',
 '{"max_runs_per_hour":60,"stop_on_action_error":false}',
 'alice', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

-- Notification preferences
INSERT INTO notification_rules (id, tenant_id, owner_id, event_types, channels, enabled, created_at, updated_at) VALUES
('c3500000-0000-4000-8000-000000000001', 'a0000000-0000-4000-8000-000000000001', 'a1000000-0000-4000-8000-000000000001', '["task.assigned","comment.created","task.due_date_approaching"]', '["in_app"]', TRUE, '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('c3500000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000001', 'a1000000-0000-4000-8000-000000000002', '["task.assigned","comment.mentioned"]', '["in_app"]', TRUE, '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

---------------------------------------------------------------
-- Tenant 2: Helix Research (scenario B - different hierarchy and terminology)
---------------------------------------------------------------
INSERT INTO tenants (id, name, slug, description, status, config, created_at, updated_at) VALUES
('a0000000-0000-4000-8000-000000000002', 'Helix Research', 'helix',
 'Research organization demonstrating a completely different hierarchy.', 'active',
 '{"terminology": {"task": "Work Item", "board": "Pipeline", "project": "Initiative", "assignee": "Owner"}, "locale": "en", "timezone": "UTC"}',
 '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO workspaces (id, tenant_id, name, slug, description, created_at, updated_at) VALUES
('b0000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000002',
 'Research Operations', 'research-ops', 'Laboratory research operations.', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO identities (id, tenant_id, type, username, display_name, email, description, status, created_at, updated_at) VALUES
('a1000000-0000-4000-8000-000000000011', 'a0000000-0000-4000-8000-000000000002', 'human', 'dana', 'Dana Director', 'dana@helix.example', 'Research director', 'active', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('a2000000-0000-4000-8000-000000000012', 'a0000000-0000-4000-8000-000000000002', 'agent', 'helix-agent', 'Helix Assistant', '', 'Research assistant agent.', 'active', '2026-01-06T09:00:00Z', '2026-01-06T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO credentials (id, tenant_id, identity_id, type, name, prefix, secret_hash, status, created_at) VALUES
('c1000000-0000-4000-8000-000000000021', 'a0000000-0000-4000-8000-000000000002', 'a1000000-0000-4000-8000-000000000011', 'password', 'login password', 'pw_dana', 'pbkdf2_sha256$120000$JMmrEEN9/aJVG1srJggGSA$pOjd4Z3bW0RIpurfaSVX9ffcwTwTMQ+TKal9LJNvSLo', 'active', '2026-01-05T09:00:00Z'),
('c1000000-0000-4000-8000-000000000022', 'a0000000-0000-4000-8000-000000000002', 'a2000000-0000-4000-8000-000000000012', 'agent_token', 'helix agent token', 'ak_helix01', 'pbkdf2_sha256$120000$gmSSx1OO7iQceZq1fVSQrQ$5ZpIxOueWmTzdlKJphT7z9dwErY4xfz5bsk6dbLIakg', 'active', '2026-01-06T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO agent_profiles (id, tenant_id, provider, model, runtime, capabilities, endpoint, status, max_concurrent_tasks, max_concurrent_executions, max_active_delegations, created_at, updated_at) VALUES
('a2000000-0000-4000-8000-000000000012', 'a0000000-0000-4000-8000-000000000002', 'anthropic', 'claude-sonnet', 'headless-cli',
 '["research","data-analysis","documentation"]', '', 'available', 2, 2, 1, '2026-01-06T09:00:00Z', '2026-01-06T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO roles (id, tenant_id, key, name, description, permissions, is_system, created_at) VALUES
('f0000000-0000-4000-8000-000000000101', 'a0000000-0000-4000-8000-000000000002', 'tenant_admin', 'Tenant Administrator', 'Full control of the tenant.',
 '["view","create","edit","delete","archive","restore","assign","move","comment","attach","transition","configure","manage_permissions","execute_automation","delegate","approve","execute","claim"]', TRUE, '2026-01-05T09:00:00Z'),
('f0000000-0000-4000-8000-000000000102', 'a0000000-0000-4000-8000-000000000002', 'member', 'Member', 'Works on items.', '["view","create","edit","assign","move","comment","attach","transition"]', TRUE, '2026-01-05T09:00:00Z'),
('f0000000-0000-4000-8000-000000000103', 'a0000000-0000-4000-8000-000000000002', 'viewer', 'Viewer', 'Read-only access.', '["view"]', TRUE, '2026-01-05T09:00:00Z'),
('f0000000-0000-4000-8000-000000000104', 'a0000000-0000-4000-8000-000000000002', 'agent_worker', 'Agent Worker', 'Autonomous work within scope.', '["view","claim","transition","comment","attach","execute"]', TRUE, '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO memberships (id, tenant_id, workspace_id, identity_id, resource_type, resource_id, role_keys, created_at) VALUES
('e1000000-0000-4000-8000-000000000011', 'a0000000-0000-4000-8000-000000000002', NULL, 'a1000000-0000-4000-8000-000000000011', 'tenant', NULL, '["tenant_admin"]', '2026-01-05T09:00:00Z'),
('e1000000-0000-4000-8000-000000000012', 'a0000000-0000-4000-8000-000000000002', NULL, 'a2000000-0000-4000-8000-000000000012', 'tenant', NULL, '["agent_worker"]', '2026-01-06T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

-- Research hierarchy schema
INSERT INTO configuration_definitions (id, tenant_id, workspace_id, domain, key, name, description, scope_type, latest_version, status, created_by, created_at, updated_at) VALUES
('c0000000-0000-4000-8000-000000000101', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 'hierarchy_schema', 'research_org', 'Research Organization', 'Program → Laboratory → Experiment → Dataset → Analysis → Workboard', 'workspace', 1, 'published', 'dana', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO configuration_versions (id, definition_id, tenant_id, version, status, document, change_summary, created_by, created_at, published_by, published_at) VALUES
('c5000000-0000-4000-8000-000000000101', 'c0000000-0000-4000-8000-000000000101', 'a0000000-0000-4000-8000-000000000002', 1, 'published',
 '{"name":"Research Organization","description":"Laboratory research hierarchy.","node_types":[{"key":"program","label":"Research Program","label_plural":"Research Programs","is_container":true,"is_board":false},{"key":"laboratory","label":"Laboratory","label_plural":"Laboratories","is_container":true,"is_board":false},{"key":"experiment","label":"Experiment","label_plural":"Experiments","is_container":true,"is_board":false},{"key":"dataset","label":"Dataset","label_plural":"Datasets","is_container":true,"is_board":false},{"key":"analysis","label":"Analysis","label_plural":"Analyses","is_container":true,"is_board":false},{"key":"workboard","label":"Workboard","label_plural":"Workboards","is_container":false,"is_board":true}],"relationships":[{"parent":"program","child":"laboratory"},{"parent":"laboratory","child":"experiment"},{"parent":"experiment","child":"dataset"},{"parent":"dataset","child":"analysis"},{"parent":"analysis","child":"workboard"}]}',
 'Initial research hierarchy.', 'dana', '2026-01-05T09:00:00Z', 'dana', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO hierarchy_node_types (id, tenant_id, schema_id, key, label_singular, label_plural, icon, color, is_container, is_board, sort_order, active) VALUES
('c6000000-0000-4000-8000-000000000101', 'a0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'program', 'Research Program', 'Research Programs', 'globe', '#0ea5e9', TRUE, FALSE, 1, TRUE),
('c6000000-0000-4000-8000-000000000102', 'a0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'laboratory', 'Laboratory', 'Laboratories', 'layers', '#0ea5e9', TRUE, FALSE, 2, TRUE),
('c6000000-0000-4000-8000-000000000103', 'a0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'experiment', 'Experiment', 'Experiments', 'flask', '#8b5cf6', TRUE, FALSE, 3, TRUE),
('c6000000-0000-4000-8000-000000000104', 'a0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'dataset', 'Dataset', 'Datasets', 'database', '#22c55e', TRUE, FALSE, 4, TRUE),
('c6000000-0000-4000-8000-000000000105', 'a0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'analysis', 'Analysis', 'Analyses', 'chart', '#f59e0b', TRUE, FALSE, 5, TRUE),
('c6000000-0000-4000-8000-000000000106', 'a0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'workboard', 'Workboard', 'Workboards', 'kanban', '#f59e0b', FALSE, TRUE, 6, TRUE)
ON CONFLICT (id) DO NOTHING;

INSERT INTO hierarchy_relationship_rules (id, tenant_id, schema_id, parent_key, child_key, required, ordered) VALUES
('c7000000-0000-4000-8000-000000000101', 'a0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'program', 'laboratory', TRUE, FALSE),
('c7000000-0000-4000-8000-000000000102', 'a0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'laboratory', 'experiment', TRUE, FALSE),
('c7000000-0000-4000-8000-000000000103', 'a0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'experiment', 'dataset', FALSE, FALSE),
('c7000000-0000-4000-8000-000000000104', 'a0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'dataset', 'analysis', FALSE, FALSE),
('c7000000-0000-4000-8000-000000000105', 'a0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'analysis', 'workboard', FALSE, FALSE)
ON CONFLICT (id) DO NOTHING;

INSERT INTO hierarchy_nodes (id, tenant_id, workspace_id, schema_id, node_type_key, parent_id, name, description, metadata, path, depth, position, created_by, created_at, updated_at) VALUES
('d0000000-0000-4000-8000-000000000101', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'program', NULL, 'Helix Program 2026', '', '{}', '/d0000000-0000-4000-8000-000000000101/', 0, 0, 'dana', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('d0000000-0000-4000-8000-000000000102', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'laboratory', 'd0000000-0000-4000-8000-000000000101', 'Protein Lab', '', '{}', '/d0000000-0000-4000-8000-000000000101/d0000000-0000-4000-8000-000000000102/', 1, 0, 'dana', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('d0000000-0000-4000-8000-000000000103', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'experiment', 'd0000000-0000-4000-8000-000000000102', 'Experiment 042: Protein Folding', '', '{}', '/d0000000-0000-4000-8000-000000000101/d0000000-0000-4000-8000-000000000102/d0000000-0000-4000-8000-000000000103/', 2, 0, 'dana', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('d0000000-0000-4000-8000-000000000104', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'dataset', 'd0000000-0000-4000-8000-000000000103', 'Q1 Measurement Runs', '', '{}', '/d0000000-0000-4000-8000-000000000101/d0000000-0000-4000-8000-000000000102/d0000000-0000-4000-8000-000000000103/d0000000-0000-4000-8000-000000000104/', 3, 0, 'dana', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('d0000000-0000-4000-8000-000000000105', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'analysis', 'd0000000-0000-4000-8000-000000000104', 'Folding Kinetics Analysis', '', '{}', '/d0000000-0000-4000-8000-000000000101/d0000000-0000-4000-8000-000000000102/d0000000-0000-4000-8000-000000000103/d0000000-0000-4000-8000-000000000104/d0000000-0000-4000-8000-000000000105/', 4, 0, 'dana', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('d0000000-0000-4000-8000-000000000106', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 'c0000000-0000-4000-8000-000000000101', 'workboard', 'd0000000-0000-4000-8000-000000000105', 'Lab Workboard', '', '{}', '/d0000000-0000-4000-8000-000000000101/d0000000-0000-4000-8000-000000000102/d0000000-0000-4000-8000-000000000103/d0000000-0000-4000-8000-000000000104/d0000000-0000-4000-8000-000000000105/d0000000-0000-4000-8000-000000000106/', 5, 0, 'dana', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO configuration_definitions (id, tenant_id, workspace_id, domain, key, name, description, scope_type, latest_version, status, created_by, created_at, updated_at) VALUES
('c0000000-0000-4000-8000-000000000102', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 'workflow', 'research_pipeline', 'Research Pipeline', 'Proposed → Approved → Running → Analyzing → Published.', 'workspace', 1, 'published', 'dana', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO configuration_versions (id, definition_id, tenant_id, version, status, document, change_summary, created_by, created_at, published_by, published_at) VALUES
('c5000000-0000-4000-8000-000000000102', 'c0000000-0000-4000-8000-000000000102', 'a0000000-0000-4000-8000-000000000002', 1, 'published',
 '{"name":"Research Pipeline","initial_state":"proposed","states":[{"key":"proposed","label":"Proposed","category":"open","color":"#94a3b8","is_initial":true,"sort_order":0},{"key":"approved","label":"Approved","category":"open","color":"#0ea5e9","sort_order":1},{"key":"running","label":"Running","category":"active","color":"#f59e0b","sort_order":2},{"key":"analyzing","label":"Analyzing","category":"active","color":"#8b5cf6","sort_order":3},{"key":"published","label":"Published","category":"done","color":"#22c55e","is_terminal":true,"sort_order":4}],"transitions":[{"key":"approve","from":"proposed","to":"approved","label":"Approve"},{"key":"begin_run","from":"approved","to":"running","label":"Begin Run"},{"key":"analyze","from":"running","to":"analyzing","label":"Analyze Results"},{"key":"publish","from":"analyzing","to":"published","label":"Publish Findings"}]}',
 'Initial research workflow.', 'dana', '2026-01-05T09:00:00Z', 'dana', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO workflow_definitions (id, tenant_id, key, version, document, published_by, published_at, created_at) VALUES
('c0000000-0000-4000-8000-000000000102', 'a0000000-0000-4000-8000-000000000002', 'research_pipeline', 1,
 '{"name":"Research Pipeline","initial_state":"proposed","states":[{"key":"proposed","label":"Proposed","category":"open","color":"#94a3b8","is_initial":true,"sort_order":0},{"key":"approved","label":"Approved","category":"open","color":"#0ea5e9","sort_order":1},{"key":"running","label":"Running","category":"active","color":"#f59e0b","sort_order":2},{"key":"analyzing","label":"Analyzing","category":"active","color":"#8b5cf6","sort_order":3},{"key":"published","label":"Published","category":"done","color":"#22c55e","is_terminal":true,"sort_order":4}],"transitions":[{"key":"approve","from":"proposed","to":"approved","label":"Approve"},{"key":"begin_run","from":"approved","to":"running","label":"Begin Run"},{"key":"analyze","from":"running","to":"analyzing","label":"Analyze Results"},{"key":"publish","from":"analyzing","to":"published","label":"Publish Findings"}]}',
 'dana', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id, version) DO NOTHING;

INSERT INTO task_type_definitions (id, tenant_id, workspace_id, key, name, description, icon, color, workflow_key, allow_children, attribute_schema, sort_order, active, created_at, updated_at) VALUES
('c8000000-0000-4000-8000-000000000101', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 'experiment_run', 'Experiment Run', 'A laboratory experiment.', 'flask', '#8b5cf6', 'research_pipeline', TRUE,
 '[{"key":"protocol","label":"Protocol","type":"text","required":false},{"key":"run_date","label":"Run Date","type":"date","required":false}]', 0, TRUE, '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('c8000000-0000-4000-8000-000000000102', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 'dataset_prep', 'Dataset Preparation', 'Prepare and validate datasets.', 'database', '#22c55e', 'research_pipeline', FALSE,
 '[{"key":"sample_count","label":"Sample Count","type":"integer","required":false}]', 1, TRUE, '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z'),
('c8000000-0000-4000-8000-000000000103', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 'analysis_task', 'Analysis', 'Data analysis task.', 'chart', '#f59e0b', 'research_pipeline', FALSE,
 '[{"key":"method","label":"Method","type":"text","required":false}]', 2, TRUE, '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, description, icon, color, type_key, workflow_key, task_types, owner_node_id, columns, swimlanes, wip, default_view, allowed_views, card_fields, created_by, created_at, updated_at) VALUES
('e0000000-0000-4000-8000-000000000002', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 'lab-board', 'Lab Pipeline', 'Research pipeline board.', 'kanban', '#0ea5e9', 'research_pipeline', 'research_pipeline',
 '["experiment_run","dataset_prep","analysis_task"]', 'd0000000-0000-4000-8000-000000000106',
 '[{"key":"proposed","label":"Proposed","state_keys":["proposed"],"position":0,"color":"#94a3b8"},{"key":"approved","label":"Approved","state_keys":["approved"],"position":1,"color":"#0ea5e9"},{"key":"running","label":"Running","state_keys":["running"],"position":2,"wip_limit":2,"color":"#f59e0b"},{"key":"analyzing","label":"Analyzing","state_keys":["analyzing"],"position":3,"color":"#8b5cf6"},{"key":"published","label":"Published","state_keys":["published"],"position":4,"color":"#22c55e"}]',
 '{"mode":"none"}',
 '{"behavior":"block","notify":true}',
 'kanban', '["kanban","table","list"]', '["title","type_key","priority","assignee_ids"]',
 'dana', '2026-01-05T09:00:00Z', '2026-01-05T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO workspace_sequences (workspace_id, next_number) VALUES
('b0000000-0000-4000-8000-000000000002', 5)
ON CONFLICT (workspace_id) DO NOTHING;

INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, description, workflow_key, workflow_version, state_key, priority, assignee_ids, reporter_id, creator_id, board_id, node_id, attributes, tags, version, created_at, updated_at) VALUES
('d1000000-0000-4000-8000-000000000101', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 1, 'experiment_run', 'Run folding assay batch 7', 'Execute protocol PF-11 on batch 7 samples.', 'research_pipeline', 1, 'running', 'high', '["a1000000-0000-4000-8000-000000000011"]', 'dana', 'dana', 'e0000000-0000-4000-8000-000000000002', 'd0000000-0000-4000-8000-000000000103',
 '{"protocol":"PF-11","run_date":"2026-01-12"}', '[]', 2, '2026-01-06T09:00:00Z', '2026-01-08T09:00:00Z'),
('d1000000-0000-4000-8000-000000000102', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 2, 'dataset_prep', 'Validate Q1 measurement runs', 'Integrity checks on the Q1 dataset.', 'research_pipeline', 1, 'approved', 'medium', '[]', 'dana', 'dana', 'e0000000-0000-4000-8000-000000000002', 'd0000000-0000-4000-8000-000000000104',
 '{"sample_count":148}', '[]', 1, '2026-01-06T09:30:00Z', '2026-01-06T09:30:00Z'),
('d1000000-0000-4000-8000-000000000103', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 3, 'analysis_task', 'Fit folding kinetics model', 'Fit the two-state kinetic model to Q1 data.', 'research_pipeline', 1, 'proposed', 'medium', '[]', 'dana', 'dana', 'e0000000-0000-4000-8000-000000000002', 'd0000000-0000-4000-8000-000000000105',
 '{"method":"maximum-likelihood"}', '[]', 1, '2026-01-07T09:00:00Z', '2026-01-07T09:00:00Z'),
('d1000000-0000-4000-8000-000000000104', 'a0000000-0000-4000-8000-000000000002', 'b0000000-0000-4000-8000-000000000002', 4, 'analysis_task', 'Summarize literature review', 'Agent-assisted literature summary for the folding analysis.', 'research_pipeline', 1, 'running', 'low', '["a2000000-0000-4000-8000-000000000012"]', 'dana', 'dana', 'e0000000-0000-4000-8000-000000000002', 'd0000000-0000-4000-8000-000000000105',
 '{"method":"systematic-review"}', '["research"]', 1, '2026-01-08T09:00:00Z', '2026-01-09T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state, entered_at) VALUES
('d3000000-0000-4000-8000-000000000101', 'a0000000-0000-4000-8000-000000000002', 'research_pipeline', 1, 'd1000000-0000-4000-8000-000000000101', 'running', '2026-01-08T09:00:00Z'),
('d3000000-0000-4000-8000-000000000102', 'a0000000-0000-4000-8000-000000000002', 'research_pipeline', 1, 'd1000000-0000-4000-8000-000000000102', 'approved', '2026-01-06T09:30:00Z'),
('d3000000-0000-4000-8000-000000000103', 'a0000000-0000-4000-8000-000000000002', 'research_pipeline', 1, 'd1000000-0000-4000-8000-000000000103', 'proposed', '2026-01-07T09:00:00Z'),
('d3000000-0000-4000-8000-000000000104', 'a0000000-0000-4000-8000-000000000002', 'research_pipeline', 1, 'd1000000-0000-4000-8000-000000000104', 'running', '2026-01-09T09:00:00Z')
ON CONFLICT (id) DO NOTHING;

COMMIT;
