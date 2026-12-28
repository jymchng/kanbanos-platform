# Policy Engine

The policy engine (PRD 17) answers every authorization question with an
**explainable decision**. It combines RBAC roles, declarative ABAC rules,
and membership scopes, including inheritance through the hierarchy subtree.

Code: `internal/application/policy`, `internal/domain/policy`.

## Model

- **Role** = named permission set. Permission strings come from a fixed
  action vocabulary: `view, create, edit, delete, archive, restore, assign,
  move, comment, attach, transition, configure, manage_permissions,
  execute_automation, delegate, approve, execute, claim`. New actions can be
  registered without changing the evaluator. Seeded system roles
  (`is_system = true`): `tenant_admin`, `workspace_admin`, `member`,
  `viewer`, `agent_worker`, `agent_coordinator` (tenants may add custom
  roles; see `GET /roles`).
- **Membership** binds an identity to a scope with roles:
  `resource_type in {tenant, workspace, hierarchy_node, board}`,
  `resource_id`, `role_keys[]`. A tenant-scope membership grants roles
  tenant-wide; a node membership grants them over that node's subtree.
- **Rule** (ABAC) = `effect(allow|deny) + actions[] + resource_type +
  condition + priority + enabled`. Seven declarative condition types:
  `attribute_equals`, `is_assignee`, `is_creator`, `same_hierarchy_node`,
  `in_node_subtree`, `identity_type_is`, `has_capability`.
- **Decision** = `{allowed, reason, matched_rules[]}` -- always returned so
  denials are explainable (PRD 17.4).

## Membership resolution

1. Load active memberships for the identity (tenant, workspace, node, board
   scopes).
2. Locate the resource: its node path, its board and the path of the node
   that owns the board, and its workspace. This is at most one query, skipped
   when the caller has only tenant-wide memberships and shared by all checks
   of a request.
3. Keep the roles of memberships that cover that place (a membership on node N
   covers every node whose path contains N); permissions are their union. See
   [authorization](../api/authorization.md#membership-scopes) for the table.
4. Inheritance modes (`inherit | extend | restrict | override`) are modeled
   on `InheritanceMode` for how child scopes combine inherited rights.

## Evaluation flow

For `require(ctx, action, resource)` inside application services:

1. Build the `Subject` from the context identity (type, capabilities,
   memberships, node ids) and the `Resource` (type, id, owning node/board,
   attributes such as `assignee_ids`, `creator_id`).
2. Deny by default. Evaluate ABAC rules in priority order; a matching
   enabled `deny` rule wins immediately; matching `allow` rules grant and
   are recorded in `matched_rules`.
3. Otherwise check RBAC: does any scope-valid role of the subject include
   the action for this resource?
4. Return the decision; services translate denials into
   `apperrors.Forbidden` carrying the reason.

## Transition rules

A workflow transition can add `required_permissions` and allow/deny `rules`
(role, capability, assignee, reporter). The engine answers the permissions
through `Authorize` and supplies the caller's covering roles and capabilities
through `ResolveSubject`. Both take the roles from one function (`rolesOn` in
`scope.go`), so they cannot disagree about a person. Precedence is described in
[workflow engine](workflow-engine.md#who-may-execute-a-transition).

## Agent-specific security

- Agents authenticate as identities of type `agent`; `identity_type_is` and
  `has_capability` conditions let rules target agents specifically (e.g.
  "allow claim only for identities with capability backend-development").
- Seeded roles express least privilege: `agent_worker` =
  `{view, claim, transition, comment, attach, execute}`; `agent_coordinator`
  adds `delegate, assign`.
- Concurrency limits (`max_concurrent_tasks`, `max_concurrent_executions`,
  `max_active_delegations`) are enforced in the agent service, orthogonal
  to RBAC.
- Every MCP tool call is audited with the caller identity; identity comes
  only from the token, never tool arguments (PRD 19.4).

## Example: explainable denial

```json
// carol (viewer) attempts: POST /api/v1/tasks/{id}/transitions
{
  "data": {
    "error": {
      "code": "forbidden",
      "message": "transition denied: role viewer does not grant action
                  transition on task",
      "details": {
        "action": "transition",
        "resource_type": "task",
        "reason": "role viewer does not grant action transition on task",
        "matched_rules": []
      }
    }
  }
}
```

```json
// ABAC deny-rule hit: agent without required capability attempts claim
{
  "data": {
    "error": {
      "code": "forbidden",
      "message": "claim denied: identity lacks capability research",
      "details": {
        "action": "claim",
        "matched_rules": ["deny-claim-without-research-capability"],
        "reason": "identity lacks capability research"
      }
    }
  }
}
```

`GET /policies/rules` lists rules; `GET /roles` lists roles; `GET /activity`
shows the audit trail (actor, action, resource, before/after).

## Limited reading

By default everybody in a tenant reads all its cards, boards and nodes, and
roles only decide who may change them. The tenant setting `limit_reading` limits
reading to what a role with `view` covers. It is off by default. For what an
administrator should know before turning it on, see
[limiting who reads cards](../operations/limited-reading.md).

- `GET /tenants/{id}/reading` returns the setting with a preview, and
  `PUT /tenants/{id}/reading` changes it. Both need a tenant-wide `configure`
  role and nothing else: they do not look at the caller's `ReadScope`, so whoever
  turned the setting on can turn it off, even without a `view` role. A change is
  in the audit trail with the old and the new value.
- The preview (`policy.Service.PreviewReading`) applies `ReadScope` to every
  active person and agent. It counts cards per place in SQL and compares people
  with places, so the number of statements does not depend on the number of
  people or cards.

- The rule is `ReadScope` (`internal/domain/policy/read_scope.go`): the
  caller's memberships with a `view` role, compiled into the workspaces, nodes
  (with everything below them) and boards they cover. It gives the same answer as
  the [scope rule for changes](../api/authorization.md#membership-scopes);
  `TestReadScopeAgreesWithCovers` compares the two. A tenant-wide `view` role
  reads everything.
- A card on no node and no board stays readable for everybody with a `view` role
  anywhere in its workspace. Put a card on a board or node to limit who reads it.
- Queries apply it in SQL with `ReadableCards`, `ReadableBoards` and
  `ReadableNodes`, so that totals, pages and cursors are right.
- A card outside the scope is not found, like one that does not exist, for reads
  and for changes. A link from a visible card to a hidden one keeps its type, has
  no id, and is marked `"hidden": true`. The `parent_id` and
  `duplicate_of_task_id` of a visible card stay, as bare ids.
- Boards and nodes work the same way. Who may read a board may read everything on
  it. A role on a node does not cover the nodes above it: `ancestors` lists those
  with their id and `"hidden": true`, and search results and memberships leave out
  their names. Saved views and card templates of a hidden board are hidden too.
- `GET /activity` shows events about cards, boards, nodes and cycles in the scope,
  and events about people and settings. An event of any other type is left out until
  `readableAuditEvents` knows how to check it.
- A rule whose board is hidden from the reader says that the board does not exist.
- A role that may create cards in a place without a `view` permission there can
  still do so. Any other refused change of a hidden record is "not found".
- **Messages** follow the card, board, node or execution they are about. Those
  about something hidden or deleted are not listed, counted, marked as read or
  acknowledged, and appear again when access returns. Messages about no record
  stay. This covers the inbox, email deliveries, agent events and pushes,
  automation runs and executions; presence leaves out the ids of hidden cards.
- **Email** is checked before every attempt to send, as the recipient. When the
  recipient may no longer read what it is about, it becomes `cancelled`.
- **Automation alerts and digests** are about a rule, so all its recipients get
  them. Those who may not read the card of the run when the alert is sent, which
  can be hours after the run, get the title and a link to the rule, but no run.
- **The WebSocket** checks every event and notification for each connection; see
  [event architecture](event-architecture.md#limited-reading-on-the-socket).
- Rules that protect the board count every card: WIP limits, open subtasks and
  blockers. Their messages name no hidden card.
- `GET`, create and update of a single card name the assignees who cannot read it
  (`assignees_without_access`). It is a warning; the assignment is stored.
- With the setting off, a request makes no extra query. With it on, it loads the
  caller's memberships and roles if it has not done so already, and makes one more
  query when a membership is on a node.
- With the setting on, a read without an identity is refused (`unauthorized`).
  Authorization takes a missing identity for the platform itself; `ReadScope` does
  not, so that a path that loses its caller shows nothing. Background work that
  reads on behalf of the tenant passes an identity of type `system`.
- **Read paths.** `policy.PendingReadPaths` lists the paths that do not apply the
  rule yet. `TestReadPaths` calls every REST read, MCP tool and MCP resource as a
  person with one project and fails when a path is not classified, or is listed
  wrongly. `TestQueriesLimitReading` does the same for the queries themselves.
- **If the list has entries** (it is empty now), the API refuses to turn the
  setting on (409), the server, the worker and `mcp-stdio` do not
  start when a tenant has the setting on, and log an error every minute when it is
  turned on while they run. To recover, set `limit_reading` to `false`.
- **How long a change takes.** Every process keeps the setting in memory. A
  database notification tells the server and the worker about a change at once;
  all processes also read it every 5 seconds, which is the bound when the
  notification is lost, and the normal case for `mcp-stdio`. If the database
  cannot be read, a process keeps the last state it knows until it can. A process
  that never read the setting does not start.

What the setting does not limit:

- **ABAC rules** that deny `view` are checked where a single record is read and
  authorized, not in lists. Lists follow roles only.
- **Entities** and their relationships.
- **Webhooks.** An endpoint belongs to the tenant and needs a tenant-wide
  `configure` role.
- **Text people wrote**, such as a comment that quotes the title of another card.

## Design notes

- The evaluator is an interpreter over typed conditions -- no embedded
  expression language, no arbitrary code (anti-pattern 34.8).
- Scopes are data (membership rows), not code paths: adding a scope type is
  a schema-level change, not an engine rewrite.
- Because hierarchy scope resolution uses the materialized path, a subtree
  grant is checked by reading the path of one node, consistent with
  [hierarchy engine](hierarchy-engine.md).
