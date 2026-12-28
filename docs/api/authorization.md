# Authorization

Authorization in KanbanOS is hybrid: **RBAC roles** (permission sets),
**ABAC rules** (declarative conditions), and **membership scopes**
(tenant/workspace/node-subtree/board), producing **explainable decisions**.
It is enforced inside application services, never in handlers or tools.

Code: `internal/application/policy`, `internal/domain/policy`.

## Permission vocabulary

```
view create edit delete archive restore assign move comment attach
transition configure manage_permissions execute_automation delegate
approve execute claim
```

Roles map actions to named privileges. Seeded system roles:

| Role | Permissions | Typical holder |
|------|-------------|----------------|
| `tenant_admin` | all actions incl. `configure`, `manage_permissions`, `execute_automation` | alice (acme) |
| `workspace_admin` | everything except tenant-wide automation execution | workspace owners |
| `member` | `view, create, edit, assign, move, comment, attach, transition` | bob (acme) |
| `viewer` | `view` | carol (acme) |
| `agent_worker` | `view, claim, transition, comment, attach, execute` | atlas, scout, helix-agent |
| `agent_coordinator` | agent_worker + `delegate, assign` | coordinator agents (atlas on its project scope) |

Tenants can define custom roles (rows in `roles` with `is_system=false`);
`GET /roles` lists them.

## Membership scopes

A membership binds identity + scope + roles:

- `resource_type=tenant` -- roles apply tenant-wide.
- `resource_type=workspace` -- roles apply within the workspace.
- `resource_type=hierarchy_node` -- roles apply to the node **and its
  subtree** (resolved via materialized paths, see
  [hierarchy engine](../architecture/hierarchy-engine.md)).
- `resource_type=board` -- roles apply to one board.

**A role counts only where its membership covers the resource.** An identity
with several memberships gets the union of the roles that cover the resource,
never of all roles it holds:

| Resource | Memberships whose roles count |
|----------|-------------------------------|
| on a node | tenant, the node's workspace, that node or a node above it |
| on a board | tenant, the board's workspace, that board, the node that owns the board or a node above it |
| on both | any of the above |
| on neither (unplaced card or entity, a workspace's board list, creating a board) | tenant, and any membership inside the same workspace |
| tenant-level | tenant only |
| the caller's own event subscriptions and messages | any |

Two rules come on top. To reach a card, entity or node that names its node or
board, the caller needs a tenant membership, or a node or board membership on
the place it names; a workspace membership, or a node membership that covers
only the owner of the board, adds roles there but does not open it alone. And a
board *definition* can be read from any membership in its workspace, while its
cards and activity, and every change to it, follow the table.

A card or board that a check names only by id (delegation, handoff notes) is
located first. When the node, board or capability lookup fails, the request is
denied.

A resource that names no node and no board is **tenant-level**: only
`resource_type=tenant` memberships count for it, both for scope and for the
roles considered. `tenant_admin` held on a project node does not administer the
tenant. Resources that are not tenant administration but name no node or board
(board definitions, unplaced tasks, the caller's own event subscriptions) set
`AnyMembership` on `policy.Resource`: narrower memberships reach them too, with
the roles in the table above.

Example from seed: atlas has a tenant-scope `agent_worker` membership plus a
project-node membership with `["agent_worker","agent_coordinator"]` --
coordination rights only inside that project subtree.

Inheritance across nested scopes is modeled with four modes
(`inherit | extend | restrict | override`); deny rules always win over
inherited allows.

## Checking access before an upgrade

Earlier releases let a role count on every node and board its holder could
reach. `kanbanos-access-report -database "$DATABASE_URL"` compares that rule with
the current one and lists, for each identity with a workspace, node or board
membership, the resources and actions that end. It needs no migration, and
PostgreSQL refuses writes on its connection. It prints names, ids and card
numbers, no card content, email addresses or credentials. It covers every
action a role can carry, including some that no service asks for on that kind of
resource. Memberships on nodes that no
longer exist are listed on their own: they grant nothing now, while their roles
used to count wherever the identity had access. `handoff` is a handoff note, `view content` a board's cards and
activity.

## Tenant administration

Identities, credentials, memberships, tenants and workspaces are tenant-level
resources. The permission must come from a tenant-scoped membership.

| Endpoint | Requires | Self-service / notes |
|----------|----------|----------------------|
| `GET /me` | authentication | own identity and memberships |
| `GET /identities` | authentication | directory, used by assignee pickers |
| `GET /identities/{id}` | authentication | `memberships` is only included for yourself or with `manage_permissions` |
| `POST /identities` | `manage_permissions` | |
| `PUT /identities/{id}` | `manage_permissions` | own display name, email, description and metadata |
| `POST /identities/{id}/credentials` | `manage_permissions` | |
| `GET /identities/{id}/credentials` | `manage_permissions` | own credentials |
| `DELETE /credentials/{id}` | `manage_permissions` | own credentials |
| `GET /memberships` | `manage_permissions` | own, with `?identity_id=<self>` |
| `POST /memberships` | `manage_permissions` | never above yourself, see below |
| `DELETE /memberships/{id}` | `manage_permissions` | |
| `POST /agents` | `configure` and `manage_permissions` | creates an identity and a credential |
| `GET /tenants`, `GET /tenants/{id}` | authentication | own tenant only; any other is `404` |
| `PUT /tenants/{id}` | `configure` | own tenant only; any other is `404` |
| `GET /tenants/{id}/reading`, `PUT /tenants/{id}/reading` | `configure` | the limit on reading, and what it hides from whom; own tenant only |
| `POST /tenants` | system actor | always `403` through REST |
| `GET /workspaces`, `GET /workspaces/{id}` | authentication | own tenant only |
| `POST /workspaces` | `configure` | |
| `/webhooks`, `/webhooks/{id}`, `/webhooks/{id}/test`, `/webhooks/deliveries[/{id}]` | `configure` | reads too: deliveries carry event payloads and receiver responses |
| `GET /failed-steps`, `POST /failed-steps/retry`, `POST /failed-steps/dismiss` | `configure` | tenant |
| `GET /notification-rules`, `POST /notification-rules` | authentication | own rules; another owner's need `configure` |

**No granting above yourself.** A membership can only carry roles whose
permissions are all held by the caller through its own tenant-scoped
memberships, whatever the scope of the new membership. Unknown role keys are a
validation error. The identity service applies this, so grants made through the
agent service follow the same rule.

**Pattern for services.** Take the `Enforcer` in the constructor and call
`policy.RequireTenant(ctx, enforcer, action, resourceType, tenantID)` before
reading or writing anything; it returns the `Forbidden` error to pass on.

**In the web app.** `useMayAdminister(permission, resourceType)` decides whether
to offer such an action, and `NeedsPermission` is the line shown in its place.
An action is only hidden when neither a tenant-wide role nor an enabled `allow`
rule could grant it; when that cannot be loaded, it stays and the server decides.

**System actor.** A context without an identity is the platform itself (worker,
login before authentication) and is always allowed. Every authenticated
transport must therefore install the identity first: REST does so behind
`requireAuth`, MCP HTTP and stdio through `AuthContext`.

## Configuration and content writes

Reads need authentication only. The services do the checks, so REST and MCP
answer with the same `forbidden` error.

| Endpoint | Requires | Decided on |
|----------|----------|------------|
| `POST /configurations`, `POST /configurations/import`, `PUT /configurations/{id}/draft`, `POST /configurations/{id}/publish` | `configure` | tenant |
| `POST /automations`, `PUT /automations/{id}`, `DELETE /automations/{id}` | `configure` | tenant: actions run as the platform |
| `POST /automations`, `PUT /automations/{id}` that leave a rule with `create_task` enabled | `create` too | the board on which the rule creates cards; the worker does not check it again |
| `POST /automations/schedule-preview` | `configure` | tenant |
| `POST /task-types`, `POST /entity-types` | `configure` | tenant |
| `POST /tags`, `POST /tag-categories` | `configure` | tenant |
| `POST /tags/bind`, `POST /tags/unbind` | `edit` | the tagged task, entity or node |
| `POST /tasks` (MCP `create_task`, `POST /agent/tasks`, card templates) | `create` | the card's place; with both a node and a board, each of them; with a parent, the parent card |
| `PUT /tasks/{id}` with a new `board_id` or `parent_id` | `edit`, plus `create` | `edit` on the card where it is, `create` on the new board or parent card |
| `POST /boards`, `POST /boards/import` with an owner node | `configure`, twice | the workspace (the board, when an import replaces it) and the owner node |
| `DELETE /tasks/{id}` (archive), `POST /tasks/{id}/cancel` | `archive` | the card |
| `POST /entities` | `create` | the node in `hierarchy_node_id` |
| `PUT /entities/{id}`, `DELETE /entities/{id}`, restore | `edit`, `archive`, `restore` | the entity's node |
| Entity relationships | `edit` on the source, `view` on the target | their nodes |
| `POST /hierarchy-nodes` | `create` | the parent node; for a root node, the tenant |
| `PUT /hierarchy-nodes/{id}`, `DELETE /hierarchy-nodes/{id}`, `POST /hierarchy-nodes/{id}/restore` | `edit`, `archive`, `restore` | the node |
| `POST /hierarchy-nodes/{id}/move` | `move` | the node and its new parent; for a move to the root, the tenant |
| `POST /hierarchy-node-relationships` | `edit` on the source, `view` on the target | the nodes |
| `PUT /agents/{id}` | `configure` | tenant; an agent sets its own `status` and `endpoint` unless it is disabled |
| `actions` on `POST /tasks/{id}/transitions` (MCP `transition_task`) | `transition`, plus per action: `assign` for `assign`; `edit` for `set_fields`, `add_tags`, `remove_tags`, `create_link`; `comment` for `comment`, `notify` | the card; the workflow's published `automatic_actions` need only `transition` |

**Moves are decided at both ends.** A role where a card is now does not put it
somewhere else, and a card's own node is no permission on a new board. The node
that owns a board counts as that board. A card's node and board, a board and its
owner node, and a node and its parent must be in the same workspace; anything
else is a `validation_failed` error, for every role. Sending the board, parent or
owner a card or board already has is not a move. Automations and workflow actions
cannot move a card; changing only its place in the hierarchy is not possible
either, except by moving the node itself.

An entity on no node can be reached from any membership in its workspace, like
an unplaced task.
The seeded `member` role has no `archive`, `restore` or `configure`, so members
cannot archive or cancel cards. A tenant that wants this grants `archive` to the
role.

Publication hooks (`SyncSchema`, `UpsertMaterialized`) do not check again,
because `Publish` did. Automation actions run in the worker as the system
actor, and the tags they set are recorded as created by `system`.

## Ids in requests

A workspace, board or node id in a request must name a record of the caller's
tenant. The answer is the same for an id that does not exist and for one of
another tenant, so it does not tell whether a record exists elsewhere. REST and
MCP share these checks.

| Write | Ids | Answer for an id the tenant does not have |
|-------|-----|-------------------------------------------|
| `POST /memberships` | `workspace_id`; `resource_id` as `resource_type` says | `400` |
| `POST /configurations` | `workspace_id`; `scope_id` as `scope_type` says (left out for `tenant`) | `400` |
| `POST /task-types`, `/entity-types`, `/tags` | `workspace_id` | `400` |
| `POST /milestones`, `/components`, `/versions` | `workspace_id` | `400` |
| `POST /card-templates`, `PUT /card-templates/{id}` | `workspace_id` (create only), `board_id` | `400` |
| `POST /views` | `board_id` | `400` |
| `POST /boards` | `workspace_id`, `owner_node_id` | `400` |
| `POST /boards/import` | `workspace_id` | `400`; an unknown owner node is left out and reported |
| `POST /entities` | `workspace_id`, `hierarchy_node_id` | `400` |
| `POST /hierarchy-nodes` | `workspace_id`; `parent_id` | `400`; `404` for the parent |
| `POST /hierarchy-nodes/{id}/move`, `/hierarchy-node-relationships` | the nodes | `404` |
| `POST /automations`, `PUT /automations/{id}` | `workspace_id` (create only); `board_id` in the trigger and in alert routes; the board, template, type, assignees and tags of `create_task` while the rule is enabled | `400` |
| `POST /agent/subscriptions`, `PATCH /agent/subscriptions/{id}` (MCP `create_agent_subscription`, `update_agent_subscription`) | `board_id`, `task_id` | `400` |
| `POST /tasks`, `PUT /tasks/{id}` (MCP `create_task`) | `workspace_id` (create only), `board_id`, `node_id` (create only), `parent_id` | `400` |
| `POST /agent/tasks` (MCP `file_card`) | `board_id`, `parent_id` | `404` |
| `POST /boards/{id}/cycles`, `POST /tags/bind`, `/tags/unbind` | the board; the node, entity or task | `404` |

Not checked, because nothing is looked up through them: ids inside saved search
queries, view configs, automation conditions and notification mutes. They only
filter or hide what the caller can already see.

An update checks only the ids it changes, so a rule or subscription whose board
is gone can still be edited.

`scripts/foreign-references.sql` lists rows, stored by earlier versions, whose
ids do not belong to their tenant. It changes nothing: see the
[runbook](../operations/runbook.md#7-logs-and-worker-operations).

## ABAC conditions

Rules add attribute- and identity-based logic beyond roles. Each rule:
`effect(allow|deny)`, `actions[]`, optional `resource_type`, `condition`,
optional `condition_field`/`condition_value`, `priority`, `enabled`.

| Condition | Meaning |
|-----------|---------|
| `attribute_equals` | a resource attribute equals `condition_value` |
| `is_assignee` | subject is among the resource's assignees |
| `is_creator` | subject created the resource |
| `same_hierarchy_node` | subject and resource share a node |
| `in_node_subtree` | resource lies within the subject's node scope |
| `identity_type_is` | subject is human/agent/service_account |
| `has_capability` | agent subject carries the capability (matched against `condition_value`) |

## Decision algorithm

For `require(ctx, action, resource)` in a service:

1. Resolve subject: identity type, roles from active memberships (scoped as
   above), capabilities (agents).
2. Start with deny-by-default.
3. Evaluate ABAC rules by priority: first matching **deny** stops evaluation
   (denied); matching allows accumulate into `matched_rules`.
4. Fall back to RBAC: any scope-valid role containing `action` grants.
5. If the rules or the roles cannot be loaded, the request is denied.
6. Wrap up as `Decision{allowed, reason, matched_rules}`.

Services convert `allowed=false` into `apperrors.Forbidden(reason)`; REST
maps it to HTTP 403 with the reason and matched rules in `details`
([rest-api](rest-api.md)); MCP maps it into the tool error payload
([mcp/tools](../mcp/tools.md)).

## Explainable denial examples

**Viewer attempts a transition (RBAC miss):**

```json
{"data": {"error": {
  "code": "forbidden",
  "message": "transition denied: role viewer does not grant action transition on task",
  "details": {"action": "transition", "resource_type": "task",
              "matched_rules": []}}}}
```

**Agent lacks a capability required by a deny rule (ABAC hit):**

```json
{"data": {"error": {
  "code": "forbidden",
  "message": "claim denied: identity lacks capability research",
  "details": {"action": "claim",
              "matched_rules": ["deny-claim-without-research-capability"]}}}}
```

**Out-of-scope access (scope miss):** a member of workspace A requesting a
board of workspace B gets `forbidden` (scope resolution finds no granting
membership), or `not_found` where tenant scoping hides the row entirely.

`GET /policies/rules` exposes the rule set; `GET /activity` shows who did
what with `before`/`after` snapshots.

## Agent-specific security

- Agents are identities: their rights come from memberships + roles + rules,
  exactly like humans, plus capability conditions.
- Capability matching is also used functionally (task types declare
  `required_capabilities`; claiming checks them) -- distinct from, and in
  addition to, authorization.
- Concurrency limits (`max_concurrent_tasks`, ...) are quotas, not
  permissions; violations return `forbidden`/`conflict` with reasons.
- Identity for authorization always comes from the authenticated token,
  never from request payloads or tool arguments (PRD 19.4).
