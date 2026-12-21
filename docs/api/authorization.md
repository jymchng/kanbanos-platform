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

Example from seed: atlas has a tenant-scope `agent_worker` membership plus a
project-node membership with `["agent_worker","agent_coordinator"]` --
coordination rights only inside that project subtree.

Inheritance across nested scopes is modeled with four modes
(`inherit | extend | restrict | override`); deny rules always win over
inherited allows.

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
5. Wrap up as `Decision{allowed, reason, matched_rules}`.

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
