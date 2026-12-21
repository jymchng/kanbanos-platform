# COVERAGE.md -- PRD section coverage and delivery honesty contract

This file maps every PRD section (1-37) to its implementation status in
v1.0.0. It is the honesty contract of the delivery: it exists so that nobody
has to guess whether a feature is real, thin, or merely scaffolded.

Status vocabulary:

- **Implemented** -- verified by the live smoke test or code-complete against
  the contracts in `scratch/CONTRACTS.md`.
- **Partial** -- the API/service exists but is thin in a specific, named way.
- **Scaffolded** -- structures and extension points exist, runtime behavior
  is minimal.
- **Out-of-scope-initial** -- deliberately not started in this delivery.

Section names follow the PRD's table of contents; where the PRD text is
normative prose rather than a feature, the note says what the implementation
actually does.

| # | PRD section | Status | Note |
|---|-------------|--------|------|
| 1 | Overview and Goals | Implemented | The platform is built and smoke-verified as described; README.md and docs/ serve the overview role. |
| 2 | Core Concepts | Implemented | Configuration-vs-operational record split is enforced in schema, domain code, and API shapes (PRD 2.2). |
| 3 | Terminology and Localization | Partial | Terminology map and locale live in tenant config and are seeded; no UI or locale plumbing consumes them beyond storage and API. |
| 4 | Runtime Configuration and Environment | Implemented | Env vars match `.env.example`; `AUTH_SECRET` is mandatory; server/worker/migrate/mcp-stdio all read them (PRD 4.1). |
| 5 | System Architecture and Engine Catalogue | Implemented | Modular monolith with inward dependencies; all 16 engines mapped to packages (PRD 5.1, docs/architecture/overview.md). |
| 6 | Multi-Tenancy | Implemented | Tenant table + slug login; every query is tenant-scoped; `tenant_mismatch` error class exists. |
| 7 | Workspaces | Implemented | Workspace CRUD, per-workspace task numbering sequences, workspace-scoped configuration. |
| 8 | Configuration Engine | Implemented | Draft/publish, immutable versions, per-domain validators with path-addressed issues, inheritance with effective resolution, diff, import/export, publication hooks materializing runtime tables (PRD 8.2, 8.4, 8.5). |
| 9 | Hierarchy Engine | Implemented | Schema documents, node types, generic nodes, materialized path, subtree-safe reparenting with cycle prevention (PRD 9.7). |
| 10 | Hierarchy Relationships and Schema Evolution | Implemented | Parent-child relationship rules validated; typed cross-node relationships; evolution by publishing new schema versions. |
| 11 | Entity Engine | Partial | Entity types with attribute schemas, entities, and relationships fully CRUD-able; `formula` attribute type accepted in schemas but never evaluated. |
| 12 | Workflow Engine | Implemented | States, transitions, 9 interpreted guard types, required fields/permissions, assign-on-enter, versioned definitions, instances, immutable history; `approval_count_met` reads recorded review approvals so transitions can require sign-off; no arbitrary code execution (PRD 12.2-12.4). |
| 13 | Task Engine | Implemented | Optimistic concurrency (`expected_version`), atomic claims, per-workspace numbering, typed relationships, comments, rich filtering, review requests/verdicts with a per-identity queue, structured handoff notes; first-class card cancellation with a mandatory reason, persisted metadata, workflow cancelled-state handling, system comment, audit and restore. |
| 14 | Attachments and File Management | Implemented | Image attachments (png/jpeg/webp/gif, 10 MiB, magic-byte validated) stored content-addressed by the local storage driver; authenticated content download, tenant-scoped delete with dedup reference counting; web paste/drop/picker, thumbnails, lightbox and copy-markdown (PRD 29.5). |
| 15 | Tags and Taxonomy | Implemented | Tag categories, tags, bind/unbind to any target, tag filters on tasks and guards. |
| 16 | Memberships and Scopes | Implemented | Memberships scoped to tenant, workspace, hierarchy node, or board with role arrays (PRD 16.2); node-subtree scopes resolve via materialized paths. |
| 17 | Policy Engine | Implemented | System roles + custom roles, ABAC condition types, scope resolution, explainable decisions with reason and matched rules (PRD 17.1-17.4). |
| 18 | Agent Orchestration | Implemented | Profiles with capabilities and concurrency limits, atomic claim with limit checks, release, delegation records with structured handoff notes, executions with logs/token usage/cost (PRD 18.3, 18.7). |
| 19 | MCP Server | Implemented (partial push) | 34 tools, resources, prompts, stdio + Streamable HTTP, per-call audit (PRD 19.2, 19.4-19.6); server-initiated notifications: tools/resources/prompts list-changed, progress for tool calls, logging messages, capability negotiation and coalescing/bounded batching over stdio and HTTP SSE. Resource subscribe is still false. |
| 20 | Agent-Facing REST API | Implemented | `/agent/me`, task discovery, claim/release/complete, delegate, execution progress/complete/fail (PRD 20.3); `/inbox` gives each identity its filtered notifications, unread counts and mark-read flows; `/agent/subscriptions` + `/agent/events` give agents a replayable, ackable event stream. |
| 21 | Human Web UI | Implemented (core) | React 18 + TypeScript strict app under `web/` builds via Vite: config-driven sidebar navigation, kanban board with drag-and-drop + WebSocket live updates, task table/drawer, dynamic entity forms, hierarchy/workflow/entity/board designers, agents admin, automations, agent console, settings. Table/list views and the saved-view switcher exist; board, list and calendar switching is wired in the web app. |
| 22 | Automation Engine | Implemented | Triggers, condition tree (and/or/not), declarative actions (add_tag, remove_tag, create_comment, send_notification), run records, loop protection (`_automation` source skip) and `max_runs_per_hour` enforcement (PRD 22.1-22.5). |
| 23 | Notification Engine | Implemented (email pending) | In-app notifications from events, notification rules, due-date scan, WebSocket push of notification messages, `@username` mention resolution, a recipient-scoped inbox API (filters, unread counts, mark-read/mark-all-read, grouping by task/thread with group mark-read, SSE live stream), per-identity type/channel preferences and mute/snooze honoured at dispatch, and webhook delivery: per-endpoint HMAC secrets, signed payloads, retries with exponential backoff, delivery records, dead-lettering, enable/disable and a test delivery endpoint. Email remains enumerated but undispatched. |
| 24 | Event Architecture and Integrations | Implemented | Transactional outbox with per-tenant sequence, `SKIP LOCKED` consumption, WebSocket hub with subscriptions + replay, agent-scoped event subscriptions with persisted replay/ack deliveries, SSE streaming and bounded retention, and outbox-driven webhook fan-out to `webhook_endpoints` with durable delivery records drained by the worker. |
| 25 | Board Engine | Implemented | Board definitions, columns as projections of workflow states, swimlanes, WIP limits, snapshot with per-column usage and over-limit flags. |
| 26 | Views and Search | Partial | Saved views API (list/create/update/delete, owner-scoped with workspace sharing) with the board saved-view UI (switcher, rename, share, default view, shareable URL state), and unified authorized search (tasks/entities/nodes/boards) implemented; board/list/calendar rendering with switching is wired in the web UI. |
| 27 | Backend Engineering Standards | Implemented | Explicit constructor injection with no DI framework (27.4), TxRunner with ambient transactions (27.6), background worker process (27.8), context-based identity propagation. |
| 28 | Frontend Engineering Standards | Out-of-scope-initial | No frontend code exists; the intended approach (config-driven navigation, terminology, dynamic forms) is documented conceptually in docs/architecture/frontend.md. |
| 29 | Security and Credential Management | Implemented | PBKDF2 credential hashing, HS256 JWTs with `jti` bound to credentials, immediate revocation checks on every request (PRD 29.2), tenant scoping, MCP audit. Explicit rate limiter not wired (error class reserved). |
| 30 | Audit and Observability | Implemented | `audit_events` with REST query surface and MCP tool-invocation/resource-access recording; JSON structured logging via slog; Prometheus `/metrics` on `METRICS_ADDR` (HTTP counts/latency, MCP tool calls, outbox/worker counters, pgx pool, Go runtime) and OTLP/HTTP tracing from `OTEL_EXPORTER_OTLP_ENDPOINT` with resource attributes, W3C traceparent propagation and spans on HTTP, MCP tools and outbox consumption; both degrade to no-ops when unconfigured (docs/operations/observability.md). |
| 31 | Demo Scenarios and Seed Data | Implemented | Idempotent seed of two tenants (`acme`, `helix`) with users, agents, capabilities, roles, hierarchies, workflows, boards, tasks (PRD 31.4 scenarios A and B). |
| 32 | Deployment and Packaging | Implemented | Multi-stage non-root Dockerfile, compose stack (postgres/migrate/server/worker/web), nginx SPA config for the web image, make targets for build/migrate/test. |
| 33 | Performance and Scaling | Partial | pgx pooling, `SKIP LOCKED` batch consumption enabling horizontal workers, GIN + trgm indexes in schema; no benchmarks or load harness (tests/performance is a placeholder). |
| 34 | Anti-Patterns | Implemented | 34.2 (no hardcoded statuses/node/task types), 34.7 (no duplicated transport logic), 34.8 (no arbitrary code from config), 34.11 (no business logic in transport) are enforced in code and codified in AGENTS.md. |
| 35 | Data Model and Storage Standards | Implemented | JSONB usage rules, GIN indexes on jsonb + trgm on text, materialized path for hierarchy, tenant FK discipline (docs/development/database.md). |
| 36 | Testing and Acceptance Scenarios | Implemented (partial) | 129 Go tests across 15 packages (guards, validation, config lifecycle/merge/import, policy decisions, task schema validation, review summaries and guard wiring, handoff service, automation conditions, MCP protocol) all green including race detection; MCP stdio end-to-end integration test (env-guarded) drives the real binary against seeded Postgres; PRD scenarios A-H remain manual/procedural. |
| 37 | Delivery Scope and Roadmap | Implemented | v1.0.0 scope delivered as described here and in CHANGELOG.md; remaining gaps are the Partial/Scaffolded rows above. |

## Quick reading guide by status

- **Partial (API thin spots to finish next):** 11 (formula evaluation),
  14 (file storage), 19 (resource subscribe), 23 (email channel),
  26 (view UI), 32 (web image), 33 (benchmarks).
- **Scaffolded:** 21 (web UI).
- **Out-of-scope-initial:** 28 (frontend standards until the UI exists).

## Cross references

- Implementation contracts used for verification:
  `scratch/CONTRACTS.md` (repo-external), endpoint truth table in
  [docs/api/rest-api.md](api/rest-api.md).
- Architecture narrative: [docs/architecture/overview.md](architecture/overview.md).
- MCP surface: [docs/mcp/overview.md](mcp/overview.md) and
  [docs/mcp/tools.md](mcp/tools.md).
