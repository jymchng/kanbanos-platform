# MCP Tool Reference

The 62 tools registered by `BuildTools`
(`internal/transport/mcp/tools.go` and `tools_messages.go`/`tools_collab.go`),
grouped by capability (PRD 19.5).

Conventions for all tools:

- **Identity**: always the authenticated caller from the token context; no
  tool accepts caller-identity arguments (PRD 19.4).
- **Authorization**: evaluated in the application services the tools call
  (see [authorization](../api/authorization.md)); failures surface as
  `forbidden` messages.
- **Errors**: application errors are returned as JSON-RPC errors with code
  `-32603`, the message, and `data`: the `tool`, the application error `code`
  and, when there are any, structured `details` (for example `missing_fields`
  or `current_version`). Branch on `data.code`, not on the message. A failure
  on our side has `data.code = internal_error` and a `data.request_id`; the
  server log has the full error under that id. Every tool rejects arguments its
  `inputSchema` does not declare with `validation_failed`, and names them in
  `details.unknown_arguments`. Protocol errors use standard codes (`-32601`
  unknown method, `-32602` invalid params). Domain-specific semantics:
  `invalid_transition` (guard failure, failing reasons included),
  `concurrency_conflict` (lost optimistic-concurrency or claim race),
  `not_found` (id not visible in the caller's tenant scope).
- **Results**: JSON payloads returned both as text content and
  `structuredContent`.

## A. Identity and discovery

| Tool | Inputs | Summary |
|------|--------|---------|
| `get_my_identity` | -- | Returns caller's identity: id, type (human/agent), username, display name. Use first. |
| `get_my_memberships` | -- | Caller's memberships: resources (tenant/workspace/node/board) and roles. Explains access scope. |
| `list_accessible_workspaces` | `limit?`, `offset?` | Workspaces visible to the caller; each may use a different hierarchy schema/terminology. |

## C. Hierarchy

| Tool | Inputs | Summary |
|------|--------|---------|
| `list_hierarchy_children` | `node_id` (required) | Children of a node. Node types are tenant configuration. |
| `get_hierarchy_ancestors` | `node_id` | Ancestor chain, root to parent. |
| `get_hierarchy_descendants` | `node_id` | Full subtree excluding the node. |
| `get_hierarchy_node` | `node_id` | One node: name, type, parent, depth, metadata. |
| `search_hierarchy` | `q` (required), `workspace_id?` | Search nodes by name within a workspace. |

Read-only; authorization is the caller's view scope. Unknown or
out-of-tenant ids yield `not_found`.

## E. Boards

| Tool | Inputs | Summary |
|------|--------|---------|
| `list_boards` | `workspace_id` (required) | Boards in a workspace. |
| `get_board` | `board_id` | Board definition: workflow, task types, columns, swimlanes, WIP config. |

## F. Workflows

| Tool | Inputs | Summary |
|------|--------|---------|
| `list_workflows` | -- | Published workflow definitions (states/transitions vary per tenant). |
| `get_available_transitions` | `task_id` | Transitions out of a task's current state, including a synthetic `reopen` for cancelled cards. `allowed` is false, with a `denied_reason`, when the caller may not execute one. `required_fields`, `guards`, `require_resolution` and `require_duplicate_of` say what the card must satisfy; they are checked on execution. Call before `transition_task` or `reopen_task`. |
| `transition_task` | `task_id`, `transition_key` (required); `note`, `resolution`, `duplicate_of_task_id`, `attributes`, `actions` | Execute a guarded transition. `attributes` are merged into the existing ones and saved only if the transition succeeds. |

Error semantics for `transition_task`:
- `invalid_transition` -- no such transition from the current state, or a
  guard failed (the message has the first failing guard's reason, e.g.
  `required field pr_url is missing`), or required fields are missing (details
  list `required_fields` and `missing_fields`).
- `validation_failed` -- a missing resolution, or a
  changed attribute that does not match the task type's schema.
- `forbidden` -- caller's roles do not grant the `transition` action, or the
  transition's `required_permissions` or `rules` deny the caller (details
  carry `reason` and `matched_rules`), or the caller lacks the permission that
  an entry in the optional `actions` needs (`assign`, `edit` or `comment`; retry
  without that action). Also when `attributes` changes a field
  the transition does not ask for and the caller lacks `edit` (details list
  the `attributes`). A transition asks for its `required_fields` and for the
  fields of its `field_exists` and `field_not_empty` guards. The field of a
  `field_equals` or `field_not_equals` guard needs `edit` unless
  `required_fields` lists it. A value equal to the stored one is not a change.
  Nothing is changed.

## G. Tasks

| Tool | Inputs | Summary |
|------|--------|---------|
| `list_my_tasks` | `workspace_id` | Tasks assigned to the caller. |
| `list_available_tasks` | `workspace_id`, `state?` | Unclaimed (unassigned) tasks for discovery. |
| `search_tasks` | `workspace_id`, `q` | Search tasks by title. |
| `get_task` | `task_id` | Full task: state, assignees, attributes, due date, current `version`. |
| `create_task` | `workspace_id`, `type_key`, `title` (required); `description`, `priority`, `assignee_ids`, `node_id`, `board_id`, `attributes`, `due_date` | Create a task of a configured type; workflow/initial state come from the type config; attributes must match the type schema (`validation_failed` otherwise). |
| `update_task` | `task_id`, `expected_version` (required); `title`, `description`, `priority`, `assignee_ids`, `attributes` | Optimistic-concurrency update. `attributes` replaces the whole object, so include the ones to keep. Stale version -> `concurrency_conflict`; reload and retry. |
| `claim_task` | `task_id`, `expected_version` | Atomically claim an unassigned task for the authenticated agent + start an execution record. A card the agent already works on is returned with its running execution and nothing changes. Lost race -> `concurrency_conflict`; concurrency limit reached -> `conflict`; missing capability -> `forbidden`. |
| `release_task` | `task_id`, `expected_version` (required) | Release a claimed task back to the pool and cancel its open execution. A task the agent does not hold -> `conflict`. |
| `complete_task` | `task_id` (required); `note`, `resolution`, `duplicate_of_task_id` | Move the task to a completed state with the same checks as `transition_task`. Never cancels a card: without a transition to a completed state it returns `invalid_transition`; use `cancel_task` to cancel. A cancelled or archived card is refused with `invalid_transition` and not reopened. |
| `cancel_task` | `task_id`, `reason` | Cancel with a mandatory 3-2000 char reason. Stores reason/actor/time, writes a system comment + `task.cancelled` event, notifies reporter/assignees. Same service path as `POST /tasks/{id}/cancel`. |
| `reopen_task` | `task_id`, `note` | Reopen a cancelled card with a mandatory 3-2000 char note. Returns it to the pre-cancellation (or initial) state, keeping the old reason/actor in history, and emits `task.reopened`. Same service path as `POST /tasks/{id}/reopen`. |
| `add_task_comment` | `task_id`, `body` (required), `internal?`, `parent_comment_id?` | Add a comment or reply; `@username` mentions are resolved to tenant identities and notify them (self-mentions are skipped). |
| `list_task_comments` | `task_id` | Threaded comments, replies nested under parents. |
| `resolve_task_comment` | `task_id`, `comment_id`, `resolved?`, `note?` | Resolve (default) or reopen a comment; records who and when. |
| `create_task_relationship` | `from_task_id`, `to_task_id`, `type_key` | Typed link: `parent_child, blocks, depends_on, related_to, duplicates, clones, caused_by, implements, tests, references`. |
| `list_task_relationships` | `task_id` | Relationships in both directions. |

The three list tools are workspace-scoped and do not apply the board triage
default of `GET /tasks?board_id=...`: cards with `triage_state` `pending` are
in their results, so there is no hidden count to report.

`create_task` creates a task directly; `file_card` (O) is the agent-facing
filing surface that records provenance: `kind`
(`follow_up | blocker | cleanup | investigation`), `blocked_reason`, an origin
`parent_id` link, and `list_filed_cards` to list the caller's own filed cards.
Both go through the task engine, so authorization and workflow rules are
identical.

## I. Agents

| Tool | Inputs | Summary |
|------|--------|---------|
| `list_agents` | -- | Registered agents with capabilities and concurrency limits (find a delegate). |
| `get_agent` | `agent_id` | One agent profile: provider, model, capabilities, limits, status. |
| `delegate_task` | `task_id`, `delegate_agent_id`, `note?` | Delegate to a capability-matched agent (coordinator flow); creates an auditable delegation record. Requires the `delegate` action (agent_coordinator). |
| `complete_agent_execution` | `execution_id`, `output_refs?` | Close an execution as completed with output references (execution id from `claim_task`). A finished or cancelled execution -> `conflict`. |
| `fail_agent_execution` | `execution_id`, `error` | Close an execution as failed with an error description. A finished or cancelled execution -> `conflict`. |
| `add_execution_progress` | `execution_id`, `log` | Append a progress log line (observable by humans watching the board). |

Notes: `delegate_agent_id` is a *target* selection, never an identity
assumption. Execution mutations are validated against the caller's own
execution records (acting on someone else's execution is `forbidden`/`not_found`).

## J. Agent messaging

| Tool | Inputs | Summary |
|------|--------|---------|
| `list_agent_endpoints` | `identity_id?`, `username?`, `host_id?`, `capability?`, `kind?`, `limit?`, `offset?` | Live endpoints published in the tenant: owner, host, session, capabilities, address. |
| `send_agent_message` | `kind`, `body` (required); exactly one of `to_identity_id`, `to_endpoint_id`, `to_topic`; `reply_to?`, `correlation_id?`, `task_id?`, `ttl_seconds?`, `idempotency_key?` | Send a JSON message (`request`, `reply` or `event`). The sender is always the caller. Requires `comment`, and `view` on `task_id`. |
| `receive_agent_messages` | `wait_seconds?` (0-30), `cursor?`, `limit?` (default 20, max 100), `endpoint_id?` | Unacknowledged messages, oldest first. They come back until acknowledged. |
| `ack_agent_message` | `message_id` | Acknowledge a received message. Idempotent. |

The audit trail (`mcp_tool_invocations`) records the arguments of
`send_agent_message` without the body. Subscribing to topics, publishing an
endpoint and tickets are REST only. Over stdio a waiting receive polls once a
second instead of being notified. See
[agent messaging](../api/agent-messaging.md).

## K. Search and catalogue

| Tool | Inputs | Summary |
|------|--------|---------|
| `search_everything` | `q` (required), `workspace_id?` | Unified authorized search across tasks, hierarchy nodes, boards, entities; results respect the caller's scope. |
| `list_task_types` | -- | Configured task types with workflows and required agent capabilities. |

## L. Inbox

| Tool | Inputs | Summary |
|------|--------|---------|
| `list_inbox` | `filter?`, `unread?`, `limit?`, `offset?` | The caller's notifications, newest first. `filter` is `all`, `unread`, `mentioned`, `assigned` or `review_requested`; `unread` keeps only unread rows. The recipient is always the token identity. |
| `get_inbox_counts` | -- | Totals: all, unread, mentioned, assigned, review requested. |
| `mark_inbox_read` | `notification_id` | Mark one notification read. Another identity's notification is `not_found`. |
| `mark_all_inbox_read` | -- | Mark every unread notification read; returns `marked_read`. |

Mirrors `GET /inbox`, `GET /inbox/counts`, `POST /inbox/{id}/read` and
`POST /inbox/read-all`. The live stream (`GET /inbox/stream`) stays REST/SSE.

## M. Reviews and handoffs

| Tool | Inputs | Summary |
|------|--------|---------|
| `request_review` | `task_id`, `reviewer_ids` (required), `note?` | Ask identities to review a task. Re-asking a reviewer starts a new round. Requires `edit` on the task. |
| `record_review_verdict` | `task_id`, `verdict` (required), `summary?` | Record `approve` or `request_changes` as the caller. `summary` is mandatory when requesting changes (max 5000 chars). Requires `comment`. |
| `list_reviews` | `task_id` | Every review request on a task with reviewer, status, verdict and summary. |
| `get_review_queue` | `limit?`, `offset?` | Pending review requests addressed to the caller across tasks. |
| `create_handoff` | `task_id`, `summary` (required); `to_identity_id?`, `to_role?`, `from_role?`, `decisions?`, `artifact_links?`, `open_questions?` | Structured handoff note on a task; the current task state is captured. Requires `comment`. |
| `list_handoffs` | `task_id` | Handoff notes on a task, oldest first. |

Same service methods as `POST /tasks/{id}/review-requests`,
`GET /tasks/{id}/reviews`, `POST /tasks/{id}/review-verdicts`,
`GET /review-queue`, `POST /tasks/{id}/handoffs` and
`GET /tasks/{id}/handoffs`.

## N. Presence and agent events

| Tool | Inputs | Summary |
|------|--------|---------|
| `heartbeat_agent_presence` | `status?`, `active_task_count?`, `task_ids?`, `metadata?` | Record the calling agent's liveness and current work. Upserts presence and feeds the board activity feed. Requires an agent profile; only for yourself. |
| `list_agent_presence` | `active_within_seconds?` (default 300), `status?`, `limit?`, `offset?` | Recently seen agents, most recent first, with status and active tasks. |
| `create_agent_subscription` | `name?`, `event_types?`, `board_id?`, `task_id?`, `status?`, `expires_at?`, `delivery?` | Subscribe to platform events (all, by type, optionally board/task scoped). Deliveries start after the latest event; no historical backfill. `delivery` is `{type: "uds", path: "..."}` to push. |
| `list_agent_subscriptions` | `limit?`, `offset?` | The caller's subscriptions with filters, status, expiry, pending deliveries and lag. |
| `get_agent_subscription` | `subscription_id` | One subscription including cursor, delivery target and lag. |
| `update_agent_subscription` | `subscription_id` (required); `name?`, `event_types?`, `board_id?`, `task_id?`, `status?`, `expires_at?`, `clear_expires_at?`, `cursor?`, `delivery?`, `clear_delivery?` | Patch. Empty `board_id`/`task_id` clears the filter, `cursor` replays from an event sequence, `clear_delivery` stops push. |
| `delete_agent_subscription` | `subscription_id` | Delete a subscription and its deliveries. |
| `list_agent_events` | `subscription_id` (required), `cursor?`, `limit?` | Poll deliveries oldest first with replay. Omit `cursor` to continue from the stored cursor; returns `next_cursor` and `has_more`. |
| `ack_agent_event` | `delivery_id` | Acknowledge a handled delivery and advance the cursor. Idempotent. |

Mirrors the `/agent/presence`, `/agent/subscriptions` and `/agent/events`
REST endpoints. `GET /agent/events/stream` (SSE) stays REST. The push
target is a Unix domain socket; in the stdio MCP process socket delivery is
not enabled (the API server enables it when configured).

## O. Filing cards

| Tool | Inputs | Summary |
|------|--------|---------|
| `file_card` | `title`, `type_key`, `kind` (required); `description?`, `priority?`, `board_id?`, `parent_id?`, `tags?`, `blocked_reason?` | File a card for outstanding work (follow-up, blocker, cleanup, investigation). The caller becomes reporter/creator and the card links to `parent_id`. The workspace comes from `parent_id` or `board_id`, never from an argument. |
| `list_filed_cards` | `limit?`, `offset?` | Cards the caller filed, newest first, with provenance and the created task. |

Same service path as `POST /agent/tasks` and `GET /agent/tasks/filed`; the
underlying task is created by the task engine with the usual guards.

## Error semantics cheat sheet

| Situation | Error the agent sees |
|-----------|---------------------|
| Transition missing a required field | `invalid_transition` + `details.missing_fields` |
| Transition failing a guard | `invalid_transition` + the first failing guard's reason |
| No transition with that key from the current state | `invalid_transition` (`no transition "x" from state "y"`) |
| `update_task`/`claim_task` with stale version | `concurrency_conflict` with current version detail |
| Another agent won the claim race | `concurrency_conflict` |
| Task type attribute missing/invalid on create, or invalid on transition | `validation_failed` with field path |
| Capability/limit violation, role too weak | `forbidden` with reason |
| Id from another tenant or deleted row | `not_found` |
| Too many tool calls for one identity/session | JSON-RPC `-32000` with `data.code = rate_limited` and `retry_after_ms` (HTTP also `429` + `Retry-After`) |
| Missing, unknown or invalid tool argument | `validation_failed` |
| Malformed `tools/call` params or unknown tool | JSON-RPC `-32602` invalid params |

See also: [overview](overview.md), [setup](setup.md),
[authentication](authentication.md), worked flows in [examples.md](examples.md).
