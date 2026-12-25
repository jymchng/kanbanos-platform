# Glossary

The vocabulary KanbanOS uses in code, APIs and documentation. Where a term
maps to a concrete type or table it is noted; deep dives live in
[architecture/](architecture/overview.md).

- **ABAC rule (policy rule)** -- a declarative authorization rule in
  `policy_rules`: effect (allow/deny), actions, optional resource type, an
  enum-typed condition, priority and enabled flag. Never code.
- **Agent** -- an identity of type `agent` plus an agent profile. Agents hold
  memberships and roles, claim work, run executions and delegate like any
  other identity, with capability-aware rules.
- **Agent execution** -- a row in `agent_executions` for one agent working on
  a task: status (`queued`, `running`, `completed`, `failed`, `cancelled`),
  input/output refs, logs, token usage and cost info. Created by a claim.
- **Agent presence** -- a self-reported heartbeat (`agent_presence`) with
  status, active task count and task ids, appended to
  `agent_presence_events` and published as `agent.presence`; it powers the
  active-agent listing and the board activity feed.
- **Agent profile / capability profile** -- `agent_profiles`, keyed by
  identity id: provider, model, runtime, capability keys, supported tools,
  endpoint, status and concurrency limits (`max_concurrent_tasks`,
  `max_concurrent_executions`, `max_active_delegations`). "Capability
  profile" is the agent-facing description of those fields, not a separate
  table.
- **Ambient transaction** -- `Store.InTx` puts a `pgx.Tx` in the context and
  repositories join it transparently; nested calls join the outer
  transaction, so a task update, workflow instance, history row and outbox
  event commit atomically.
- **AppError** -- the single application error type `{Code, Message,
  Details}` with stable codes (`not_found`, `forbidden`, `invalid_transition`,
  `concurrency_conflict`, `tenant_mismatch`, ...). REST wraps it in
  `{"data":{"error":{...}}}`; MCP maps it to JSON-RPC error data.
- **Attribute schema** -- the task-type or entity-type document defining
  attributes: key, type, required, default, validation, options and display
  hints. There are 23 attribute types; `formula` attributes carry an
  `expression` that the entity engine interprets (typed AST, whitelisted
  functions, dependency-cycle rejection) and evaluates on write and read.
- **Audit event** -- a row in `audit_events`: actor, action, resource,
  before/after snapshots, correlation id, source (`rest`, `mcp`,
  `websocket`, `worker`) and IP. Exposed through `GET /api/v1/activity`.
- **Automation / notification** -- a configured trigger, condition tree and
  declarative actions (`add_tag`, `remove_tag`, `create_comment`,
  `send_notification`, `change_status`, `assign_user`) with a rate-limited execution policy, plus the in-app
  notification inbox it feeds. Webhook delivery is implemented; the email
  channel is modeled, not sent.
- **Board, column, card** -- a board definition projects a workflow: columns
  declare `state_keys`, a card is a task rendered in the column matching its
  `state_key`, and snapshots report per-column WIP usage. There is no
  separate card record.
- **Board activity feed** -- `GET /boards/{id}/activity`, one paginated
  chronological stream merging task events, comment creation/resolution,
  workflow transitions and agent presence entries scoped to the board.
- **Card cancellation** -- `POST /tasks/{id}/cancel` with a mandatory reason:
  stores reason/actor/time, moves to a terminal cancelled state when one
  exists, writes a system comment, event and audit row; `restore` undoes it.
- **Saved view** -- a named board filter set in `board_views`, owner-scoped
  with optional workspace sharing; the web Views menu applies, saves,
  renames, shares, deletes and marks a default, and keeps state in the URL.
- **Notification inbox** -- the recipient-scoped view of notifications
  (`GET /inbox`, filters `all|unread|mentioned|assigned|review_requested`,
  counts, mark-read/mark-all-read). The recipient is always the caller.
- **Threaded comment / resolution** -- a task comment optionally carrying
  `parent_comment_id`; listing nests replies under their parent. Resolving
  records `resolved_at`, `resolved_by` and an optional note (idempotent),
  unresolving clears it.
- **Review request / verdict** -- a per-reviewer pending record on a task;
  the reviewer answers `approve` or `request_changes` with a summary.
  `GET /review-queue` is the caller's pending queue, and
  `approval_count_met` guards read approved counts.
- **Handoff note** -- a structured baton-pass record (`task_handoffs`):
  from/to identity and role, summary, decisions, artifact links, open
  questions and the task state at handoff time. Agent delegation writes one
  atomically with the delegation.
- **Capability** -- a registered agent skill key (for example
  `backend-development`) in `agent_capabilities`. Task types require them,
  claims check them, and ABAC can match them with `has_capability`.
- **Claim** -- an atomic conditional assignment of an unassigned task to an
  agent (guarded by `version`) that also creates an execution record. A lost
  race is `concurrency_conflict`; a capability or limit violation is
  `forbidden`.
- **Configuration definition and version** -- a definition is tenant +
  domain + key (optionally workspace-scoped, optionally with a parent); a
  version is an immutable row with a JSONB document, status and audit fields.
- **Draft, publish, effective** -- editing creates the next draft; publishing
  validates, freezes, bumps the latest version and runs publication hooks
  that materialize runtime tables. "Effective" is the merged document along
  the inheritance chain (objects and keyed arrays merge by key; cycles are
  rejected).
- **Credential** -- a `password`, `api_key` or `agent_token` secret stored
  only as a PBKDF2-SHA256 hash with a display prefix and status. Revocation
  is checked on every request through the JWT's `jti`.
- **Decision (policy decision)** -- the explainable authorization result
  `{allowed, reason, matched_rules[]}`. Deny by default, a matching deny rule
  wins, and services convert a denial into `forbidden` with the reason.
- **Delegation** -- an auditable handoff from a coordinator agent to a
  delegate agent for a task (`agent_delegations`: status, note, parent
  execution and execution ids). Requires the `delegate` action.
- **Domain event / outbox** -- `domain_events`: tenant, aggregate, actor,
  JSONB payload and a `seq` ordering column, written in the same transaction
  as the state change. The transactional outbox is consumed by workers and
  replayed to WebSocket clients; there is no external broker.
- **Entity, entity type** -- an entity is an instance with JSONB attributes
  validated against its entity type's attribute schema, optionally bound to a
  hierarchy node. The type is a configuration definition.
- **Guard** -- a declarative transition check: `field_exists`,
  `field_equals`, `field_not_equals`, `field_not_empty`, `tag_present`,
  `approval_count_met`, `subtasks_in_state`, `actor_is_assignee`,
  `agent_artifact_present`. `EvaluateGuard` interprets it, returns pass plus
  a human reason, and unknown types fail closed. No user code runs.
- **Hierarchy node / materialized path** -- a row in `hierarchy_nodes`
  (schema, node type, parent, name, metadata, position, archive) with `path`
  like `/rootId/.../ownId/` and `depth` = segments - 1. Subtrees are prefix
  queries; moves rewrite the subtree in one transaction with cycle prevention.
- **Hierarchy schema / node type / relationship rule** -- a configuration
  document declaring node types (labels, container/board flags, metadata
  schema) and which parent types may contain which child types, required or
  ordered.
- **Identity** -- an `identities` row of type `human`, `agent` or
  `service_account`, with a tenant-unique username, display name and status.
  Credentials and memberships hang off it.
- **MCP** -- Model Context Protocol: JSON-RPC 2.0, protocol version
  `2024-11-05`, served over stdio and Streamable HTTP as a first-class
  transport, not a wrapper around REST.
- **MCP prompt** -- a server-defined instruction template (`prompts/list`,
  `prompts/get`). Six exist, each rendering a step-by-step procedure over the
  tool catalogue.
- **MCP resource** -- a read-only URI-addressed view under the `platform://`
  scheme (for example `platform://tasks/{task_id}`), served by
  `resources/list` and `resources/read`. No generic "read any table" resource
  exists.
- **MCP tool** -- a named operation with a JSON Schema input, exposed through
  `tools/list` and `tools/call`. Each is a thin adapter over an application
  service; 35 exist in groups A/C/E/F/G/I/K.
- **Membership, role, inheritance mode** -- a membership binds an identity to
  a scope (`tenant`, `workspace`, `hierarchy_node`, `board`) with role keys;
  node scopes cover the subtree. A role is a named permission set (six system
  roles plus custom ones) drawn from the fixed action vocabulary. Nested
  scopes combine via `inherit`, `extend`, `restrict` or `override`; deny rules
  still win.
- **Optimistic concurrency** -- writes send the `version` they read as
  `expected_version`; a stale write returns `concurrency_conflict` (HTTP 409)
  with the current version.
- **Platform JWT** -- the HS256 token signed with `AUTH_SECRET`, carrying
  `sub`, `tid`, `typ`, `jti`, `iat` and `exp` (24 hours; `scope` reserved).
  Bound to a revocable credential.
- **State, transition, workflow definition** -- a workflow document declares
  states (label, category open/active/done/cancelled, initial/terminal flags)
  and keyed transitions with required permissions/fields, guards,
  assign-on-enter and notify-on-enter. Executing a transition is the only way
  a task changes state, in one transaction with history and an event.
- **Workflow instance and history** -- one instance row per task (workflow
  key, version, current state, entered-at) and append-only history rows
  (from/to state, transition, actor, note, timestamp, version).
- **Streamable HTTP / stdio** -- the two MCP transports: HTTP is `POST /mcp`
  with a bearer JWT (batches allowed, `DELETE` closes a session, no SSE);
  stdio is one process per client with the token supplied at startup,
  JSON-RPC on stdout and logs on stderr.
- **Task, task type** -- a task is the core work item: per-workspace number,
  type, pinned workflow key/version, state, priority, assignees, attributes,
  tags and a `version`. A task type is configuration tying a kind to a
  workflow, attribute schema and required agent capabilities.
- **Tenant** -- the top-level isolation boundary (`tenants`), resolved by
  slug at login; its `config` JSONB carries terminology, locale and timezone.
  Every query is tenant-scoped from the token's `tid`.
- **Terminology map** -- a key-to-label map in tenant config (for example
  `{"task": "Task", "board": "Board"}`), seeded per tenant. It is stored and
  served; the tenant locale formats dates and numbers in the web app, while
  string translation is a documented partial area.
- **Web app** -- the React 18 + TypeScript SPA under `web/` (Vite, TanStack
  Query, React Router, Tailwind). It is a separate deployable frontend that
  talks to `/api/v1` and `/api/v1/ws`; the Go backend never serves HTML.
- **WebSocket hub / replay** -- the in-process hub at `/api/v1/ws`: clients
  subscribe by event type and aggregate id, receive pushed events and
  notifications, and can replay outbox events after a sequence number.
- **Worker** -- the `cmd/worker` process: consumes outbox batches
  (automations, notifications) and runs the minute-interval due-date scan.
  Multiple workers are safe (`SKIP LOCKED`); restarting is safe because
  unpublished events stay in the table.
- **Workspace** -- a container inside a tenant scoping work and
  configuration, with a slug unique per tenant and its own task numbering
  sequences.
- **Demo tenants** -- `acme` (software organization) and `helix` (research
  organization), loaded by the idempotent `000002_seed_demo` migration for
  development.
