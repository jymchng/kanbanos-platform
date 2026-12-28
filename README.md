<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <img src="docs/assets/logo-light.svg" alt="KanbanOS logo" width="128">
  </picture>
</p>

<h1 align="center">KanbanOS</h1>

<p align="center">
  <a href="https://github.com/jymchng/kanbanos-platform/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/jymchng/kanbanos-platform/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://github.com/jymchng/kanbanos-platform/releases"><img alt="Release" src="https://img.shields.io/github/v/release/jymchng/kanbanos-platform?include_prereleases&amp;sort=semver"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/License-MIT-yellow.svg"></a>
  <a href="go.mod"><img alt="Go 1.25" src="https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&amp;logoColor=white"></a>
  <a href="docker-compose.yml"><img alt="PostgreSQL 16" src="https://img.shields.io/badge/PostgreSQL-16-4169E1?logo=postgresql&amp;logoColor=white"></a>
  <a href="docs/mcp/overview.md"><img alt="MCP: 62 tools" src="https://img.shields.io/badge/MCP-62%20tools-6E56CF"></a>
  <a href="api/openapi/openapi.yaml"><img alt="OpenAPI 3" src="https://img.shields.io/badge/OpenAPI-3.0-85EA2D?logo=openapiinitiative&amp;logoColor=black"></a>
  <a href="docs/api/rest-api.md"><img alt="REST + WebSocket" src="https://img.shields.io/badge/API-REST%20%2B%20WebSocket-0EA5E9"></a>
  <a href="docs/architecture/domain-model.md"><img alt="Multi-tenant" src="https://img.shields.io/badge/tenancy-multi--tenant-7C3AED"></a>
  <a href="docs/architecture/policy-engine.md"><img alt="RBAC + ABAC" src="https://img.shields.io/badge/auth-RBAC%20%2B%20ABAC-10B981"></a>
  <a href="docker-compose.yml"><img alt="Docker Compose" src="https://img.shields.io/badge/Docker-compose-2496ED?logo=docker&amp;logoColor=white"></a>
  <a href="docs/index.md"><img alt="Docs" src="https://img.shields.io/badge/docs-extensive-blue"></a>
  <a href="https://github.com/jymchng/kanbanos-platform/stargazers"><img alt="GitHub stars" src="https://img.shields.io/github/stars/jymchng/kanbanos-platform?style=flat&amp;logo=github"></a>
  <a href="https://github.com/jymchng/kanbanos-platform/forks"><img alt="GitHub forks" src="https://img.shields.io/github/forks/jymchng/kanbanos-platform?style=flat&amp;logo=github"></a>
  <a href="https://github.com/jymchng/kanbanos-platform/issues"><img alt="GitHub issues" src="https://img.shields.io/github/issues/jymchng/kanbanos-platform?logo=github"></a>
  <a href="https://github.com/jymchng/kanbanos-platform/pulls"><img alt="GitHub pull requests" src="https://img.shields.io/github/issues-pr/jymchng/kanbanos-platform?logo=github"></a>
  <a href="https://github.com/jymchng/kanbanos-platform/graphs/contributors"><img alt="Contributors" src="https://img.shields.io/github/contributors/jymchng/kanbanos-platform?logo=github"></a>
  <a href="https://github.com/jymchng/kanbanos-platform/commits/main"><img alt="Last commit" src="https://img.shields.io/github/last-commit/jymchng/kanbanos-platform?logo=github"></a>
  <a href="https://github.com/jymchng/kanbanos-platform/graphs/commit-activity"><img alt="Commit activity" src="https://img.shields.io/github/commit-activity/m/jymchng/kanbanos-platform"></a>
  <a href="https://github.com/jymchng/kanbanos-platform"><img alt="Repo size" src="https://img.shields.io/github/repo-size/jymchng/kanbanos-platform"></a>
</p>

KanbanOS is a fully configurable, AI-agent-first work orchestration platform: a
modular-monolith Go backend with PostgreSQL, a transactional event backbone, a
Model Context Protocol (MCP) server as a first-class transport, and a
conventionally deployed REST/WebSocket API.

Everything a product team usually hardcodes -- organizational hierarchy, task
types, workflow states and transitions, board columns, entity schemas, even
terminology -- is configuration in KanbanOS. Two seeded tenants demonstrate the
point: `acme` runs a software org (Federation > Organization > Department >
Team > Project > Board) while `helix` runs a research org (Program >
Laboratory > Experiment > Dataset > Analysis > Workboard) on the same binaries.

## Key differentiators

1. **Fully configurable hierarchy.** Node types, parent-child relationship
   rules, and labels are tenant configuration, not code. Generic nodes are
   stored with materialized paths; subtrees, ancestors, and reparenting are
   server-side operations.
2. **Fully configurable workflows.** States, transitions, declarative guards
   (`field_exists`, `tag_present`, `approval_count_met`, ...), required
   fields, assign-on-enter, and notify-on-enter are interpreted configuration.
   Guards never execute user code.
3. **Fully configurable entities and task types.** Attribute schemas
   (23 attribute types) drive validation, boards, cards, and search facets.
4. **Configurable terminology.** Tenant config carries a terminology map, so
   one deployment can say "Task/Board/Project" and another
   "Experiment/Workboard/Program".
5. **Agents as first-class participants.** Agents are identities with
   credentials, roles, capability profiles, concurrency limits, atomic task
   claims, execution records (logs, token usage, cost), presence heartbeats,
   an inbox with `@username` mention delivery, review requests/verdicts,
   structured handoff notes and auditable delegation.
6. **MCP as a first-class transport.** 35 typed tools, resources, and prompts
   are served over stdio and Streamable HTTP, backed by the same application
   services as REST -- no duplicated business logic.
7. **Explainable authorization.** RBAC roles + ABAC conditions + scoped
   memberships produce decisions with human-readable reasons and matched
   rules.

## Architecture at a glance

```
                +---------------------+   +---------------------+
                |   REST /api/v1      |   |  WebSocket /api/v1/ws|
   humans ----->|  (net/http mux)     |   |  hub: subscribe,    |
                +---------+-----------+   |  replay, push       |
                          |               +----------+----------+
                          v                          |
                +---------------------+              |
                | MCP (stdio binary + |              |
                | Streamable HTTP)    |              |
                | 62 tools, resources,|              |
                | prompts             |              |
                +---------+-----------+              |
                          |                          |
                          +------------+-------------+
                                       v
                     +-------------------------------+
                     |  Application services         |  <-- all business rules,
                     |  task, board, workflow,       |      validation, authorization
                     |  hierarchy, configuration,    |
                     |  agent, policy, automation,   |
                     |  search, tag, entity, ...     |
                     +---------------+---------------+
                                     v
                     +-------------------------------+
                     |  Domain models                |  <-- plain structs, invariants,
                     |  (config vs operational)      |      guard evaluation
                     +---------------+---------------+
                                     v
                     +-------------------------------+
                     |  PostgreSQL infrastructure    |  <-- repositories, TxRunner,
                     |  outbox publisher/consumer    |      SKIP LOCKED batches
                     +-------------------------------+

    cmd/server  = REST + WS + MCP HTTP composition root
    cmd/worker  = outbox consumer (automations, notifications), due-date scans
    cmd/migrate = SQL migration runner (+ demo seed)
    cmd/mcp-stdio = local MCP server over stdin/stdout
```

Full details: [docs/architecture/overview.md](docs/architecture/overview.md).

## Quickstart

Prerequisites: Go (per `go.mod`: 1.25), Docker with Compose, PostgreSQL 16
(local runs), Node 22.22.2 or later (web UI development and the compose web image).

### Option A: Docker Compose

```bash
# 1. Postgres
docker compose up -d postgres

# 2. Migrations + demo seed. Plain `up` applies every migration, including
#    000002_seed_demo; cmd/migrate has no -seed flag.
docker compose run --rm migrate \
  -database "postgres://kanbanos:kanbanos@postgres:5432/kanbanos?sslmode=disable" up

# 3. API server, worker and the web UI (http://localhost:3000)
docker compose up -d --no-deps server worker web
```

Then log in:

```bash
curl -s -X POST http://localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"tenant_slug":"acme","username":"alice","password":"password123"}'
```

### Option B: Make targets (local Go + Postgres)

```bash
make build                       # binaries into ./bin (server, worker, migrate, mcp-stdio)
./bin/kanbanos-migrate -database "postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable" up
AUTH_SECRET=dev-secret-change-me ./bin/kanbanos-server
# in another shell
AUTH_SECRET=dev-secret-change-me ./bin/kanbanos-worker
```

`AUTH_SECRET` is mandatory: the server refuses to start without it. The
migration binary applies `migrations/*.sql` and tracks them in
`schema_migrations`; plain `up` also applies the demo seed
(`000002_seed_demo`). For production, point `-migrations` at a directory
without the seed migration (see the [runbook](docs/operations/runbook.md)).
The `make seed` target and the compose `migrate` service still pass a
`-seed` flag the runner does not define; `up` is the working command today.

### Web UI

The React 18 + TypeScript (strict) frontend under `web/` is implemented and
builds with `npm run build` (Vite). It covers configuration-driven sidebar
navigation; the Kanban board with drag-and-drop, keyboard card moves,
filters, saved views (API-backed with a localStorage fallback), calendar view
and virtualized columns; the task
list and a task detail drawer with Details / Thread / Activity tabs
(threaded comment replies and resolution); the notification center (bell
and inbox page); the agent dashboard and review queue; dynamic entity forms;
admin-gated board creation; the hierarchy, workflow, entity and board
designers; agent administration; automations; the agent console; and tenant
settings. Run it with
`make web-install && make web-dev` (Vite proxies `/api` to `:8080`) or via
the compose `web` service (nginx serves the SPA and proxies the API and
WebSocket). Manual UI checklists live in `web/docs/`.
See [docs/COVERAGE.md](docs/COVERAGE.md) for the honest status of every area.

## Demo credentials

All demo data is loaded by migration `000002_seed_demo`.

| Tenant | Slug    | Identity     | Type          | Credential / notes                        |
|--------|---------|--------------|---------------|-------------------------------------------|
| Acme   | `acme`  | `alice`      | human         | password `password123`, role tenant_admin |
| Acme   | `acme`  | `bob`        | human         | password `password123`, role member       |
| Acme   | `acme`  | `carol`      | human         | password `password123`, role viewer       |
| Acme   | `acme`  | `atlas`      | agent         | agent_token credential; capabilities: backend-development, code-review, testing |
| Acme   | `acme`  | `scout`      | agent         | agent_token credential; capabilities: research, data-analysis, documentation |
| Helix  | `helix` | `dana`       | human         | password `password123`, research director |
| Helix  | `helix` | `helix-agent`| agent         | agent_token credential                    |

Agent tokens: seeded agent credentials store PBKDF2 hashes of random secrets
(prefixes `ak_atlas01`, `ak_scout01`, `ak_helix01`; the plaintext secrets are
not recoverable). Transports authenticate with platform JWTs whose `jti`
references an active credential row -- see
[docs/api/authentication.md](docs/api/authentication.md) and
[docs/mcp/setup.md](docs/mcp/setup.md) for how to mint one today
(`scripts/mktoken`) and which issuance gap remains.

## Connecting MCP clients

**stdio (local, e.g. Claude Desktop):**

```json
{
  "mcpServers": {
    "kanbanos": {
      "command": "/path/to/kanbanos/bin/kanbanos-mcp-stdio",
      "args": ["-database", "postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable",
               "-auth-secret", "dev-secret-change-me"],
      "env": { "KANBANOS_TOKEN": "<platform JWT for the calling identity>" }
    }
  }
}
```

**Streamable HTTP (remote):** enable `MCP_HTTP_ENABLED=true` (listens on
`MCP_HTTP_ADDR`, default `:8081`), then POST JSON-RPC 2.0 to `/mcp` with
`Authorization: Bearer <jwt>`:

```bash
curl -s -X POST http://localhost:8081/mcp \
  -H 'Authorization: Bearer <jwt>' -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

Details and worked agent workflows: [docs/mcp/overview.md](docs/mcp/overview.md),
[docs/mcp/setup.md](docs/mcp/setup.md), [docs/mcp/examples.md](docs/mcp/examples.md).

## Project layout

```
kanbanos/
  cmd/
    server/         REST + WebSocket + MCP HTTP composition root
    worker/         background jobs (outbox consumption, due-date scan)
    migrate/        migration runner (up/down; the demo seed is migration 000002)
    mcp-stdio/      MCP over stdio for local integrations
  internal/
    domain/         plain domain models + invariants (workflow guards, events, ...)
    application/    application services (one package per engine)
    infrastructure/postgres/  repositories, TxRunner, outbox publisher/consumer
    transport/
      http/         REST handlers, middleware, envelope/error mapping
      websocket/    hub with subscriptions + replay
      mcp/          JSON-RPC server, tool registry, resources, prompts
    shared/         errors, authx (JWT), hash (PBKDF2), ctx, id, clock,
                    pagination, validate
  migrations/       000001_init (schema), 000002_seed_demo, 000003-000032 feature migrations
  scripts/          mktoken (mint dev JWTs), genhash (PBKDF2 helper)
  api/openapi/      OpenAPI 3.0 specification (openapi.yaml)
  docs/             this documentation tree
  tests/            integration/ (repository, migrations, agent IPC/messages, live updates,
                    MCP, analytics, triage, auth, query budgets and performance), performance/ (opt-in API latency
                    harness); e2e planned
  web/              React 18 + TypeScript SPA (Vite, strict TS)
  Makefile, docker-compose.yml, Dockerfile, .env.example
```

## Testing

```bash
make test          # go test ./...
make test-race     # with the race detector
make vet           # go vet ./...
make lint          # golangci-lint (if installed)
```

Unit and integration tests live beside the code under `internal/...` and in
`tests/integration/`; the Go suite is 618 top-level test functions across 46
packages. The MCP stdio end-to-end test is skipped unless
`KANBANOS_INTEGRATION=1` and a seeded PostgreSQL is available (CI sets it up).
PRD acceptance scenarios A-H remain manual. Strategy and planned scenarios:
[docs/development/testing.md](docs/development/testing.md).

## Implementation status (summary)

- Implemented and smoke-verified: auth + revocation, tenancy/workspaces,
  configuration engine (draft/publish/versions/effective/diff/import/export),
  hierarchy engine (nodes, moves, subtrees, relationships), workflow engine
  (guards, instances, history), task engine (optimistic concurrency, atomic
  claims, threaded comments with resolution, relationships, attachment
  metadata, review requests/verdicts/queue, handoff notes, card cancellation
  with a reason), boards + snapshots + views API + board activity feed,
  entities, tags, agent orchestration (claim/complete/delegate/executions,
  presence heartbeats), `@username` mentions + agent inbox, policy engine,
  automations + notifications + audit, outbox + WebSocket hub with replay,
  webhook delivery (signed, retried, dead-lettered), MCP (62 tools, resources,
  prompts, server-initiated notifications, plus an explicit per-identity
  token-bucket rate limiter) over stdio and Streamable HTTP, formula attribute
  evaluation, Prometheus metrics and OTLP tracing.
- Web UI: implemented React/TypeScript SPA (Reading Room visual design)
  covering the board (drag-and-drop, keyboard moves, filters, saved views
  with rename/sharing/defaults/URL state, calendar view), task detail drawer
  (threads, reviews, handoffs, cancel), notification center, agent dashboard
  and review queue, designers, admin and settings.
- Scaffolded or partial: none; the remaining Partial areas (MCP resource
  subscribe, email channel, view/search polish, benchmarks) are tracked in
  [docs/COVERAGE.md](docs/COVERAGE.md).
- The full section-by-section verdict lives in
  [docs/COVERAGE.md](docs/COVERAGE.md); treat it as the delivery's honesty
  contract.

## Documentation map

The complete index is [docs/index.md](docs/index.md). Highlights:

- Architecture: [overview](docs/architecture/overview.md),
  [backend](docs/architecture/backend.md),
  [domain model](docs/architecture/domain-model.md),
  [configuration engine](docs/architecture/configuration-engine.md),
  [hierarchy engine](docs/architecture/hierarchy-engine.md),
  [workflow engine](docs/architecture/workflow-engine.md),
  [policy engine](docs/architecture/policy-engine.md),
  [event architecture](docs/architecture/event-architecture.md),
  [frontend](docs/architecture/frontend.md)
- API: [REST reference](docs/api/rest-api.md),
  [authentication](docs/api/authentication.md),
  [authorization](docs/api/authorization.md),
  [attachments](docs/api/attachments.md),
  [concurrent updates](docs/api/concurrent-updates.md),
  [cancellation](docs/api/cancellation.md),
  [agent mentions and inbox](docs/api/agent-inbox.md),
  [agent events](docs/api/agent-events.md),
  [agent messaging](docs/api/agent-messaging.md)
- MCP: [overview](docs/mcp/overview.md), [setup](docs/mcp/setup.md),
  [authentication](docs/mcp/authentication.md), [tools](docs/mcp/tools.md),
  [resources](docs/mcp/resources.md), [prompts](docs/mcp/prompts.md),
  [examples](docs/mcp/examples.md)
- Development: [setup](docs/development/setup.md),
  [testing](docs/development/testing.md),
  [database](docs/development/database.md),
  [code generation](docs/development/code-generation.md),
  [CI](docs/CI.md)
- Deployment: [docker](docs/deployment/docker.md),
  [production](docs/deployment/production.md),
  [configuration](docs/deployment/configuration.md),
  [backup and recovery](docs/deployment/backup-and-recovery.md)
- Operations: [observability](docs/operations/observability.md),
  [runbook](docs/operations/runbook.md),
  [multi-agent collaboration experiment](docs/operations/multi-agent-collaboration-experiment.md)
- Reference: [coverage](docs/COVERAGE.md), [FAQ](docs/FAQ.md),
  [glossary](docs/GLOSSARY.md), [releases](docs/RELEASES.md),
  [roadmap](docs/ROADMAP.md), [changelog](CHANGELOG.md)
