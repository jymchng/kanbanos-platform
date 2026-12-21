# Architecture Overview

KanbanOS is a **modular monolith**: one deployable API process, one worker
process, and one optional stdio process, organized into strict internal
layers. There is no microservice split and no message broker; PostgreSQL is
both the system of record and the event backbone.

## Layers and dependency direction

Dependencies point inward only. Transport knows application; application
knows domain; infrastructure implements domain/application interfaces.
Domain knows nobody.

```
 transport/http      transport/websocket     transport/mcp        cmd/*
   (REST handlers)      (hub, replay)      (JSON-RPC, tools)   (composition roots)
            \                  |                  /                 |
             \                 |                 /                  |
              +--------> application services <--+                 |
              |   task, board, workflow, hierarchy, configuration, |  <-- business rules,
              |   agent, policy, automation, search, tag,          |      validation, authz
              |   entity, identity, tenant, notification, audit    |
              |                    |                               |
              |                    v                               |
              |            domain models                           |  <-- structs, invariants,
              |   (workflow guards, events, policy, ...)           |      pure functions
              |                    ^                               |
              |                    | implements interfaces          |
              +--------> infrastructure/postgres                   |  <-- SQL, TxRunner,
                          (repos, store, outbox)                   |      SKIP LOCKED
```

Rules enforced in review (see [AGENTS.md](../../AGENTS.md)):

- Handlers and tools are thin: decode, call one service method, map errors.
- Business logic lives in `internal/application`, invariants in
  `internal/domain`.
- Repositories are the only place with SQL; every query is tenant-scoped.
- Shared primitives (`internal/shared`) may be imported by all layers.

## Composition roots

`cmd/server/main.go` constructs everything explicitly with constructor
injection (PRD 27.4, no DI framework):

1. `postgres.New` (pgx pool) -> repositories (one per engine).
2. Application services, each receiving its repo interface plus collaborators
   (e.g. task service receives workflow service, policy service, outbox).
3. `wireConfigurationEngine` registers per-domain validators and publication
   hooks that materialize published configuration into runtime tables.
4. WebSocket hub, HTTP server, and (optionally) the MCP Streamable HTTP
   listener on `MCP_HTTP_ADDR`.

`cmd/worker` composes the smaller surface it needs (automation, notification,
tag services) and loops over outbox batches; `cmd/mcp-stdio` composes the
same services as the API server and serves JSON-RPC on stdin/stdout.

## The 16 engines (PRD 5.1) mapped to packages

| # | Engine | Application package | Domain package | Notes |
|---|--------|--------------------|----------------|-------|
| 1 | Configuration | `application/configuration` | `domain/configuration` | versions, inheritance, hooks, import/export |
| 2 | Hierarchy | `application/hierarchy` | `domain/hierarchy` | schema docs, nodes, materialized path |
| 3 | Entity | `application/entity` | `domain/entity` | entity types with attribute schemas |
| 4 | Workflow | `application/workflow` | `domain/workflow` | guards interpreted in `EvaluateGuard` |
| 5 | Task types | `application/task` (`TaskTypeService`) | `domain/task` | attribute schemas, capabilities |
| 6 | Task | `application/task` (`Service`) | `domain/task` | concurrency, claims, relationships, threads, reviews, handoffs |
| 7 | Board | `application/board` | `domain/board` | definitions, snapshots |
| 8 | View | `application/board` (views endpoints) | `domain/board` | saved views API + board/list/calendar UI (see COVERAGE 26) |
| 9 | Tag | `application/tag` | `domain/tag` | categories, bindings |
| 10 | Policy | `application/policy` | `domain/policy` | roles, ABAC rules, decisions |
| 11 | Agent orchestration | `application/agent` | `domain/agent` | profiles, executions, delegation, presence |
| 12 | Automation | `application/automation` | `domain/automation` | triggers, conditions, actions |
| 13 | Notification | `application/notification` | `domain/notification` | in-app inbox, mention delivery, rules |
| 14 | Event | `infrastructure/postgres` (outbox) | `domain/event` | outbox + websocket hub |
| 15 | Search | `application/search` | -- | fan-out over authorized sources |
| 16 | Audit | `application/audit` | `domain/audit` | actor/action/resource trail |

## Request flow examples

**Human updates a task through REST:**

```
PUT /api/v1/tasks/{id} (Authorization: Bearer <jwt>)
  -> http middleware: parse JWT, check credential active (jti),
     build appctx identity (+ X-Workspace-ID)
  -> handler decodes body (must include expected_version)
  -> task.Service.Update:
       policy check (edit action on task resource)
       load task, verify expected_version
       repo.Update in InTx (version+1) + outbox event task.updated
  -> envelope response {"data": {...}, "meta": {...}}
  -> websocket hub pushes event to subscribers; worker consumes it for
     automations/notifications
```

**Agent claims a task through MCP:**

```
tools/call claim_task {task_id, expected_version}
  -> mcp AuthContext already resolved identity from bearer JWT (or stdio
     KANBANOS_TOKEN, verified at process start + credential active check)
  -> tool delegates to agent.Service / task.Service.ClaimForAgent
  -> atomic conditional UPDATE (assignee_ids, version+1) guarded by
     unassigned + version; concurrency-limit counters checked
  -> execution record created (status running), events task.claimed +
     agent.execution.started, MCP invocation audited
  -> JSON-RPC result with structuredContent
```

**Transition with a guard failure:**

```
POST /api/v1/tasks/{id}/transitions {transition_key: "submit_review"}
  -> task.Service.Transition: guard context built (attributes, tags,
     approvals, subtask states, artifacts)
  -> workflow.ValidateTransition finds transition, evaluates guards
  -> guard fails (e.g. pr_url missing): 409 invalid_transition with details
     naming the failing guard ("required field pr_url is missing")
```

More flows: [docs/api/rest-api.md](../api/rest-api.md),
[docs/mcp/examples.md](../mcp/examples.md).

## Process model

- `kanbanos-server`: HTTP on `HTTP_ADDR`, WebSocket upgrade on
  `/api/v1/ws`, optional MCP HTTP on `MCP_HTTP_ADDR`.
- `kanbanos-worker`: outbox consumption loop (automations + notifications),
  due-date scan every minute. Multiple workers are safe (SKIP LOCKED).
- `kanbanos-mcp-stdio`: one process per client session, talks to the same
  database directly (no network hop to the API).
- `kanbanos-migrate`: one-shot runner; applies pending migrations (`up`, the
  default) or steps back with `-dir down`.

The React/TypeScript SPA under `web/` is a separate deployable frontend that
talks to this API (REST + WebSocket); see [frontend](frontend.md) for its
architecture.

See also: [backend conventions](backend.md),
[domain model](domain-model.md), [event architecture](event-architecture.md),
and the engine deep-dives: [configuration](configuration-engine.md),
[hierarchy](hierarchy-engine.md), [workflow](workflow-engine.md),
[policy](policy-engine.md).
