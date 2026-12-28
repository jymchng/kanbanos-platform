# MCP Overview

KanbanOS treats the Model Context Protocol as a **first-class transport**:
the MCP server (PRD 19) is a thin adapter over the same application services
REST uses -- tools contain no business logic (anti-pattern 34.7/34.11), and
every tool call is authorized and audited identically.

Code: `internal/transport/mcp` (`protocol.go` JSON-RPC core, `tools.go`
tool catalogue, `registry.go`, `resources.go` for resources and prompts),
process entrypoints `cmd/mcp-stdio` (local) and `cmd/server` (Streamable
HTTP).

## Capabilities

Protocol: JSON-RPC 2.0, `protocolVersion 2024-11-05`, server
`{"name":"kanbanos","version":"1.2.0"}`.

| Capability | Supported | Notes |
|------------|-----------|-------|
| `tools` | yes | 62 tools, `listChanged: true` (server pushes `notifications/tools/list_changed`) |
| `resources` | yes (read) | URIs under `platform://...`, `subscribe: false`, `listChanged: true` |
| `prompts` | yes | 6 prompts, `listChanged: true` |
| `logging` | yes | `logging/setLevel` sets the floor; messages arrive as `notifications/message` |
| Server-initiated notifications | yes | list-changed, progress and logging over stdio and the HTTP SSE stream |

Methods: `initialize`, `notifications/initialized`, `ping`, `logging/setLevel`,
`tools/list`, `tools/call`, `resources/list`, `resources/templates/list`,
`resources/read`, `prompts/list`, `prompts/get`. Batch request arrays are
accepted on HTTP POST. Tool results return both `content` (text) and
`structuredContent` (JSON).

`initialize` negotiates capabilities (tools/resources/prompts list-changed and
logging are advertised; the client's capabilities are recorded), returns a
`sessionId` and server instructions telling agents to discover identity,
hierarchy, boards, and tasks via tools. Streamable HTTP also returns the
session as the `Mcp-Session-Id` header.

## Server-initiated notifications (push)

The server can push JSON-RPC notifications to a connected client instead of
waiting for the next request:

| Notification | When |
|--------------|------|
| `notifications/tools/list_changed` | the tool catalogue changed (`Server.NotifyToolsListChanged`) |
| `notifications/resources/list_changed` | the resource catalogue changed |
| `notifications/prompts/list_changed` | the prompt catalogue changed |
| `notifications/progress` | a tool call supplied `_meta.progressToken`; tools report via `ReportProgress(ctx, ...)` |
| `notifications/message` | `Server.Log(ctx, level, data)` or a tool failure, filtered by `logging/setLevel` |

Delivery is safe under load: each session has a bounded queue that coalesces
list-changed duplicates (a burst becomes one message), preserves
progress/log ordering, and drops instead of blocking when a client is slow.
Notifications are only sent after `notifications/initialized`, and progress
only when the client supplied a token. On stdio, notifications and responses
share one mutex-guarded encoder so frames never interleave. On Streamable
HTTP they are delivered on the `GET /mcp` SSE stream (`Accept:
text/event-stream` with `Mcp-Session-Id`); without an open stream they stay
queued (bounded) until one connects.

## Tool catalogue (62 tools, capability groups)

Grouping follows PRD 19.5 as implemented in `BuildTools`:

| Group | Tools |
|-------|-------|
| **A. Identity and discovery** | `get_my_identity`, `get_my_memberships`, `list_accessible_workspaces` |
| **C. Hierarchy** | `list_hierarchy_children`, `get_hierarchy_ancestors`, `get_hierarchy_descendants`, `get_hierarchy_node`, `search_hierarchy` |
| **E. Boards** | `list_boards`, `get_board` |
| **F. Workflows** | `list_workflows`, `get_available_transitions`, `transition_task` |
| **G. Tasks** | `list_my_tasks`, `list_available_tasks`, `search_tasks`, `get_task`, `create_task`, `update_task`, `claim_task`, `release_task`, `complete_task`, `add_task_comment`, `list_task_comments`, `resolve_task_comment`, `create_task_relationship`, `list_task_relationships` |
| **I. Agents** | `list_agents`, `get_agent`, `delegate_task`, `complete_agent_execution`, `fail_agent_execution`, `add_execution_progress` |
| **J. Agent messaging** | `list_agent_endpoints`, `send_agent_message`, `receive_agent_messages`, `ack_agent_message` |
| **K. Search and catalogue** | `search_everything`, `list_task_types` |
| **L. Inbox** | `list_inbox`, `get_inbox_counts`, `mark_inbox_read`, `mark_all_inbox_read` |
| **M. Reviews and handoffs** | `request_review`, `record_review_verdict`, `list_reviews`, `get_review_queue`, `create_handoff`, `list_handoffs` |
| **N. Presence and agent events** | `heartbeat_agent_presence`, `list_agent_presence`, `create_agent_subscription`, `list_agent_subscriptions`, `get_agent_subscription`, `update_agent_subscription`, `delete_agent_subscription`, `list_agent_events`, `ack_agent_event` |
| **O. Filing cards** | `file_card`, `list_filed_cards` |

Full per-tool reference: [tools.md](tools.md). Resources: [resources.md](resources.md).
Prompts: [prompts.md](prompts.md).

## Design principles

1. **Shared services, no duplicated logic.** `ToolDeps` carries the exact
   application services (tenants, identities, hierarchy, boards, workflows,
   tasks, task types, agents, search, agent messaging, notifications, agent
   events). A tool is: parse args -> call service
   -> return result. Guard evaluation, optimistic concurrency, authorization
   live below.
2. **Never trust tool arguments for identity** (PRD 19.4). The caller
   identity comes exclusively from the authenticated token context; no tool
   accepts "who am I" or "act as" parameters.
3. **Audit everything.** Each `tools/call` records an invocation row
   (`mcp_tool_invocations`: tool, args, status, error, duration; not the body
   of `send_agent_message`) and each
   `resources/read` records access (`mcp_resource_access`), via the optional
   `Recorder` (wired in the API server process).
4. **Explainable failures.** Domain errors surface with their codes -- e.g.
   `invalid_transition` with failing guard reasons, `concurrency_conflict`
   on lost claim races -- so agents can correct course.
5. **Bounded work.** `tools/call` goes through a token bucket per
   identity/session so a runaway client cannot starve other agents. Denied
   calls are structured (`rate_limited`) and retryable, not dropped.

## Rate limiting

Both transports share one in-process token bucket keyed by the authenticated
identity plus the transport session (`Mcp-Session-Id` on HTTP, `stdio` for
the stdio process). It is enabled by default and configured with environment
variables:

| Variable | Default | Meaning |
|----------|---------|---------|
| `MCP_RATE_LIMIT_ENABLED` | `true` | Set `false` to disable (e.g. trusted batch jobs) |
| `MCP_RATE_LIMIT_RPS` | `50` | Tokens added per second per identity/session |
| `MCP_RATE_LIMIT_BURST` | `100` | Maximum bucket size (short bursts) |

A denied call returns JSON-RPC error code `-32000` with
`data: {"code":"rate_limited","tool":"...","retry_after_ms":N,"limit":N,"remaining":N}`.
On Streamable HTTP the response is also `429 Too Many Requests` with a
`Retry-After` header. Counters
(`kanbanos_mcp_rate_limit_decisions_total{tool,status}`) are exposed as
Prometheus text on `METRICS_ADDR`; stdio mode keeps the counters in-process.

## Transports

- **stdio**: `cmd/mcp-stdio` -- one process per client (e.g. Claude
  Desktop). Authenticates once at startup with `KANBANOS_TOKEN`; logs go to
  stderr, JSON-RPC on stdout. Setup: [setup.md](setup.md).
- **Streamable HTTP**: POST `/mcp` with bearer auth on `MCP_HTTP_ADDR`
  (default `:8081`), enabled with `MCP_HTTP_ENABLED=true`. `GET /mcp` with
  `Accept: text/event-stream` and `Mcp-Session-Id` opens the notification
  stream; DELETE closes a session.

Session auth details: [authentication.md](authentication.md).
Worked agent workflows (matching the smoke test): [examples.md](examples.md).

## What MCP does not do today

- No resource subscriptions (`resources/subscribe` is not implemented;
  list-changed and progress/log push are).
- No write tools for configuration/administration (tools are work-oriented:
  tasks, boards, hierarchy reads, agent operations); configuration management
  stays on REST.
- Rate limiting is an in-process token bucket per identity/session; it is
  not a distributed quota across a server fleet (see
  [authentication.md](authentication.md)).
