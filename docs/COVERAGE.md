# COVERAGE.md -- PRD section coverage and delivery honesty contract

This file maps every PRD section (1-37) to its implementation status in
the 1.x platform: the 1.0.0 delivery plus the collaboration and web work
merged on `main` since (see the [Unreleased](../CHANGELOG.md) changelog
section). It is the honesty contract of the delivery: it exists so that
nobody has to guess whether a feature is real, thin, or merely scaffolded.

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
| 3 | Terminology and Localization | Partial | Terminology map and locale live in tenant config and are seeded; the web shell loads the naming config at login, applies overrides and can edit them in settings. The tenant locale drives how the web app writes dates, times, relative times, durations, counts and percentages (`web/src/lib/format.ts`), is editable in settings and applies without a reload; a missing or invalid locale falls back to the browser's. Not covered: string translation (labels, plurals and the words around a formatted value stay English), the tenant `timezone` (times show in the browser's zone), week start (always Monday), sort order, byte unit names, native date inputs, raw values in version-conflict diffs, SVG graph and template diff exports, and server-generated text such as notifications. |
| 4 | Runtime Configuration and Environment | Implemented | Env vars match `.env.example`; `AUTH_SECRET` is mandatory; server/worker/migrate/mcp-stdio all read them (PRD 4.1). |
| 5 | System Architecture and Engine Catalogue | Implemented | Modular monolith with inward dependencies; all 16 engines mapped to packages (PRD 5.1, docs/architecture/overview.md). |
| 6 | Multi-Tenancy | Implemented | Tenant table + slug login; every query is tenant-scoped; `tenant_mismatch` error class exists. Saves of tenant and board settings based on an old `version` are refused with 409 ([concurrent updates](api/concurrent-updates.md)); workspaces have the check but no update route. |
| 7 | Workspaces | Implemented | Workspace CRUD, per-workspace task numbering sequences, workspace-scoped configuration. |
| 8 | Configuration Engine | Implemented | Draft/publish, immutable versions, per-domain validators with path-addressed issues, inheritance with effective resolution, diff, import/export, publication hooks materializing runtime tables (PRD 8.2, 8.4, 8.5). |
| 9 | Hierarchy Engine | Implemented | Schema documents, node types, generic nodes, materialized path, subtree-safe reparenting with cycle prevention (PRD 9.7). |
| 10 | Hierarchy Relationships and Schema Evolution | Implemented | Parent-child relationship rules validated; typed cross-node relationships; evolution by publishing new schema versions. |
| 11 | Entity Engine | Implemented | Entity types with attribute schemas, entities, and relationships fully CRUD-able; `formula` attributes are parsed to a typed AST, dependency-checked (unknown references and cycles rejected), and evaluated on entity write and read with whitelisted functions only (no arbitrary code execution). |
| 12 | Workflow Engine | Implemented | States, transitions, 9 interpreted guard types, required fields/permissions, allow/deny transition rules (role, assignee, reporter, capability) with explainable denials, assign-on-enter, versioned definitions, instances, immutable history; `approval_count_met` reads recorded review approvals so transitions can require sign-off; no arbitrary code execution (PRD 12.2-12.4). |

| 13 | Task Engine | Implemented | Optimistic concurrency (`expected_version`), atomic claims, per-workspace numbering, typed relationships, threaded comments with replies and resolution, rich filtering, review requests/verdicts with a per-identity queue, structured handoff notes; first-class card cancellation with a mandatory reason, persisted metadata, workflow cancelled-state handling, system comment, audit and restore; agent-facing `cancel_task`/`reopen_task` MCP tools, reporter/assignee cancellation notifications, a note-required reopen transition that preserves the cancellation record, and a board/URL/saved-view cancelled filter; a triage inbox for incoming cards with persisted accept/assign/duplicate/decline decisions, bulk actions and board exclusion until triaged, with the hidden pending count reported to board-list callers. |
| 14 | Attachments and File Management | Implemented | Image attachments (png/jpeg/webp/gif, 10 MiB, magic-byte validated) stored content-addressed by the local storage driver; authenticated content download, tenant-scoped delete with dedup reference counting; web paste/drop/picker, thumbnails, lightbox and copy-markdown (PRD 29.5). |
| 15 | Tags and Taxonomy | Implemented | Tag categories, tags, bind/unbind to any target, tag filters on tasks and guards. |
| 16 | Memberships and Scopes | Implemented | Memberships scoped to tenant, workspace, hierarchy node, or board with role arrays (PRD 16.2); node-subtree scopes resolve via materialized paths. |
| 17 | Policy Engine | Implemented | System roles + custom roles, ABAC condition types, scope resolution, explainable decisions with reason and matched rules (PRD 17.1-17.4). |

| 18 | Agent Orchestration | Implemented | Profiles with capabilities and concurrency limits, atomic claim with limit checks, release, delegation records with structured handoff notes, executions with logs/token usage/cost, and self-only presence heartbeats with an active-agent listing (PRD 18.3, 18.7). |
| 19 | MCP Server | Implemented (partial push) | 62 tools, resources, prompts, stdio + Streamable HTTP, per-call audit and a configurable per-identity/session token-bucket rate limiter with structured errors (PRD 19.2, 19.4-19.6); server-initiated notifications: tools/resources/prompts list-changed, progress for tool calls, logging messages, capability negotiation and coalescing/bounded batching over stdio and HTTP SSE. Resource subscribe is still false. |
| 20 | Agent-Facing REST API | Implemented | `/agent/me`, task discovery, claim/release/complete, delegate, execution progress/complete/fail, presence heartbeat/listing (PRD 20.3); agents can file follow-up cards (`POST /agent/tasks`, kinds follow_up/blocker/cleanup/investigation, origin link, board visibility) and list their own (`GET /agent/tasks/filed`); `/inbox` gives each identity its filtered notifications, unread counts and mark-read flows; `/agent/subscriptions` + `/agent/events` give agents a replayable, ackable event stream. |
| 21 | Human Web UI | Implemented (core) | React 18 + TypeScript strict SPA under `web/` builds via Vite, with the Reading Room visual design: config-driven sidebar navigation, admin-gated board creation, kanban board with drag-and-drop, keyboard moves, filters, saved views (switcher with rename/sharing/defaults/URL state) and virtualized columns plus WebSocket live updates, task table and task detail drawer (Details/Thread/Activity, threaded comments, reviews, handoffs, cancel), notification center (bell and inbox page), agent dashboard and review queue, dynamic entity forms, hierarchy/workflow/entity/board designers, agents admin, automations, agent console, settings. Board, list and calendar views with switching are wired; UI changes are gated by the CI web build plus the manual checklists in `web/docs/`. |
| 22 | Automation Engine | Implemented | Triggers (due-date rules run once per card and due date, with a 24-hour look-back; WIP limit rules run once each time a card puts a column over its limit), condition tree (and/or/not), declarative actions (add_tag, remove_tag, create_comment, send_notification, change_status, assign_user; the webhook_received trigger and the other PRD actions are not implemented and are refused when a rule is saved), run records, loop protection (rules skip their own events, chains stop after 5 rule runs, stops recorded as failed runs) and `max_runs_per_hour` enforcement (PRD 22.1-22.5). |
| 23 | Notification Engine | Implemented (email pending) | In-app notifications from events, notification rules, due-date scan (due soon and overdue, once per assignee and due date), WebSocket push of notification messages, `@username` mention resolution, a recipient-scoped inbox API (filters, unread counts, mark-read/mark-all-read, grouping by task/thread with group mark-read, SSE live stream), per-identity type/channel preferences and mute/snooze honoured at dispatch, and webhook delivery: per-endpoint HMAC secrets, signed payloads, retries with exponential backoff, delivery records, dead-lettering, enable/disable and a test delivery endpoint. Email remains enumerated but undispatched. |
| 24 | Event Architecture and Integrations | Implemented | Transactional outbox with per-tenant sequence, `SKIP LOCKED` consumption, WebSocket hub with subscriptions + replay, agent-scoped event subscriptions with persisted replay/ack deliveries, SSE streaming and bounded retention, and outbox-driven webhook fan-out to `webhook_endpoints` with durable delivery records drained by the worker. |
| 25 | Board Engine | Implemented | Board definitions with policy-authorized CRUD and validation (workspace, key, published workflow, column states, views, duplicate keys), columns as projections of workflow states, swimlanes, WIP limits, snapshot with per-column usage and over-limit flags, the merged board activity feed (task events, comments, transitions, agent presence), and portable board/view JSON export plus validated import with dry-run diffs and rename/replace/skip conflicts. |
| 26 | Views and Search | Partial | Saved views API (list/create/update/delete, owner-scoped with workspace sharing) with the board saved-view UI (switcher, rename, share, default view, shareable URL state), and unified authorized search (tasks/entities/nodes/boards) implemented; board/list/calendar rendering with switching is wired in the web UI. |
| 27 | Backend Engineering Standards | Implemented | Explicit constructor injection with no DI framework (27.4), TxRunner with ambient transactions (27.6), background worker process (27.8), context-based identity propagation. |
| 28 | Frontend Engineering Standards | Implemented (core) | The React 18 + TypeScript strict SPA under `web/` follows the intended approach: configuration-driven navigation, tenant terminology overrides, dynamic forms and a typed API client. Vitest covers board rendering, drag-and-drop, virtualization and render performance; the CI web gate runs typecheck + build only, and the manual checklists in `web/docs/` cover UI behavior. |
| 29 | Security and Credential Management | Implemented | PBKDF2 credential hashing, HS256 JWTs with `jti` bound to credentials, immediate revocation checks on every request (PRD 29.2), tenant scoping, MCP audit, and an explicit MCP token-bucket rate limiter per identity/session (`MCP_RATE_LIMIT_*`, structured `rate_limited` errors with retry hints). |
| 30 | Audit and Observability | Implemented | `audit_events` with REST query surface and MCP tool-invocation/resource-access recording; JSON structured logging via slog; Prometheus `/metrics` on `METRICS_ADDR` (HTTP counts/latency, MCP tool calls and rate-limit decisions, outbox/worker counters, pgx pool, Go runtime) and OTLP/HTTP tracing from `OTEL_EXPORTER_OTLP_ENDPOINT` with resource attributes, W3C traceparent propagation and spans on HTTP, MCP tools and outbox consumption; both degrade to no-ops when unconfigured (docs/operations/observability.md). |
| 31 | Demo Scenarios and Seed Data | Implemented | Idempotent seed of two tenants (`acme`, `helix`) with users, agents, capabilities, roles, hierarchies, workflows, boards, tasks (PRD 31.4 scenarios A and B). |
| 32 | Deployment and Packaging | Implemented | Multi-stage non-root Dockerfile, compose stack (postgres/migrate/server/worker/web), `web/Dockerfile` (Node 20 build served by nginx with API/WebSocket proxying), make targets for build/migrate/test, and a CI web-build gate. |
| 33 | Performance and Scaling | Partial | pgx pooling, `SKIP LOCKED` batch consumption enabling horizontal workers, GIN + trgm indexes in schema; an opt-in harness (`tests/performance`) seeds a throwaway database and reports latency percentiles and throughput for board snapshot, board list, filtered list, search and transition over HTTP (docs/development/api-performance.md). Still missing: a baseline from a quiet machine, any automated latency regression gate, and measurements of claim races, outbox throughput and subtree moves. |
| 34 | Anti-Patterns | Implemented | 34.2 (no hardcoded statuses/node/task types), 34.7 (no duplicated transport logic), 34.8 (no arbitrary code from config), 34.11 (no business logic in transport) are enforced in code and codified in AGENTS.md. |
| 35 | Data Model and Storage Standards | Implemented | JSONB usage rules, GIN indexes on jsonb + trgm on text, materialized path for hierarchy, tenant FK discipline (docs/development/database.md). |
| 36 | Testing and Acceptance Scenarios | Implemented (partial) | 618 top-level Go test functions across 46 packages (guards, validation, config lifecycle/merge/import, policy decisions, board authorization/validation, task schema validation, attachments, mentions, threaded comments, review summaries and guard wiring, handoff and presence services, board activity feed, agent event subscriptions, observability encoding/propagation, webhook signing/retry, automation conditions, formula parsing/evaluation, rate-limit buckets, metrics, MCP protocol); the MCP stdio end-to-end integration test (env-guarded) drives the real binary against seeded Postgres; the Vitest web suites (105 test files) cover the board, admin, shell and collaboration views and run in CI. PRD scenarios A-H remain manual/procedural. |
| 37 | Delivery Scope and Roadmap | Implemented | The 1.0.0 scope plus the merged 1.x collaboration and web work is delivered as described here and in CHANGELOG.md; remaining gaps are the Partial rows above and the candidate directions in docs/ROADMAP.md. |

## Quick reading guide by status

- **Partial (API/UI thin spots to finish next):** 3 (string translation, tenant timezone),
  19 (resource subscribe), 23 (email channel), 26 (remaining view/search
  polish), 33 (quiet-machine baseline, regression gate, write-path benchmarks).
- **Implemented (core), verified manually for UI:** 21 (web UI) and
  28 (frontend standards) -- the SPA exists and builds in CI; Vitest covers the
  board, but CI does not run it yet.
- **Scaffolded:** none.
- **Out-of-scope-initial:** none.

## Cross references

- Implementation contracts used for verification:
  `scratch/CONTRACTS.md` (repo-external), the endpoint truth table in
  [docs/api/rest-api.md](api/rest-api.md) and the OpenAPI spec at
  [api/openapi/openapi.yaml](../api/openapi/openapi.yaml).
- Architecture narrative: [docs/architecture/overview.md](architecture/overview.md).
- MCP surface: [docs/mcp/overview.md](mcp/overview.md) and
  [docs/mcp/tools.md](mcp/tools.md).
