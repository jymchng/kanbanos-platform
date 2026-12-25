# Roadmap

This roadmap records what shipped in 1.0.0, what is honestly incomplete, and
candidate directions. It contains **no dates and no commitments**. Where this
page and [COVERAGE.md](COVERAGE.md) disagree, COVERAGE.md wins; where it and
[CHANGELOG.md](../CHANGELOG.md) disagree, the changelog wins for what shipped.

## Delivered in 1.0.0 (2026-12-01)

The initial implementation covers:

- **Foundation** -- Go modular monolith (Go 1.25), PostgreSQL 16 schema
  (45+ tables), migration runner with `schema_migrations`, Dockerfile and
  compose stack, Makefile, OpenAPI spec under `api/openapi/`.
- **Tenancy and identity** -- tenants, workspaces, identities
  (human/agent/service account), PBKDF2 credentials, immediate revocation via
  JWT `jti`, memberships with tenant/workspace/node/board scopes.
- **Configuration engine** -- immutable versions, draft/publish, per-domain
  validators with JSON-path issues, inheritance with effective resolution,
  diff, import/export, publication hooks.
- **Hierarchy engine** -- configurable node types and relationship rules,
  generic nodes with materialized paths, subtree moves, archive/restore,
  cross-node relationships.
- **Workflow engine** -- states, transitions, nine interpreted guard types,
  required fields/permissions, assign/notify on enter, pinned versions,
  instances and append-only history.
- **Work, boards and entities** -- tasks with optimistic concurrency,
  atomic claims, comments, relationships and attachment metadata; boards with
  columns, swimlanes, WIP snapshots and saved views API; entity types and
  instances; tags.
- **Policy engine** -- RBAC roles, ABAC rules, scope resolution, explainable
  decisions.
- **Agents** -- profiles, capability catalogue, claims, concurrency limits,
  executions with logs/token usage/cost, delegation records, agent-facing REST
  API.
- **Events and automation** -- transactional outbox, worker consumption,
  WebSocket hub with replay, automations with loop protection, in-app
  notifications, due-date scan, audit.
- **MCP** -- 34 tools at release (35 on current main), resources under
  `platform://`, 6 prompts, stdio and Streamable HTTP transports,
  per-invocation audit.
- **Observability** -- Prometheus `/metrics` (HTTP, MCP, outbox/worker, pgx
  pool, Go runtime) and OTLP/HTTP tracing with W3C propagation, both
  no-ops when unconfigured.
- **Web app** -- React 18 + TypeScript SPA under `web/` with the core views
  listed in COVERAGE row 21.
- **Documentation** -- README, AGENTS.md, architecture/API/MCP/development/
  deployment docs, COVERAGE, changelog and OpenAPI.

## Delivered in 1.1.0 (2026-12-25)

The main additions; the [changelog](../CHANGELOG.md) has all of them.

- **Agent communication** (PR #1): `@username` mentions resolved to tenant
  identities with in-app delivery, and the recipient-scoped inbox API
  (`GET /inbox`, counts, mark-read / mark-all-read).
- **Board UX** (PR #2): drag-and-drop card moves, keyboard move menu, board
  filters and saved views in the web app.
- **Threaded comments and presence** (PR #3): comment replies, resolution,
  `comment_stats`, agent presence heartbeats and the merged board activity
  feed.
- **Review and handoff** (PR #4): review requests, approve/request-changes
  verdicts, the per-identity review queue, structured handoff notes, and
  `approval_count_met` reading recorded approvals.
- **Task detail and operations UI** (PR #6): task detail drawer (Details /
  Thread / Activity), notification center, agent dashboard, review queue and
  shared loading/error/empty states.
- **Reading Room redesign** (PR #5): visual redesign of the web app.
- **Card cancellation** (PR #7): cancel a card with a mandatory reason,
  cancelled-state handling, system comment, audit and restore.
- **Saved-view switcher** (PR #14): rename, sharing, per-board default and
  shareable URL state on top of the board saved views.
- **Observability** (PR #17): Prometheus metrics and OTLP tracing on the
  server and worker (see [operations/observability.md](operations/observability.md)).
- **Calendar view** (PR #15): board tasks in a calendar with
  drag-to-reschedule.
- **Webhook delivery and MCP push** (PR #32): outbox-driven webhook fan-out
  with durable delivery records, plus server-initiated MCP notifications.
- **Board administration and performance** (PR #8, #35): admin-gated board
  creation in the web UI and policy-authorized board CRUD on the API;
  virtualized board columns with memoized cards and a Vitest web suite.
- The MCP catalogue grew to 35 tools with `resolve_task_comment`.

## Known gaps

These are the Partial areas documented in
[COVERAGE.md](COVERAGE.md). They are gaps, not mysteries.

| Area | Status | What is missing |
|------|--------|-----------------|
| Formula attributes (COVERAGE 11) | Done | `formula` expressions are parsed to a typed AST, dependency-checked and evaluated on entity write/read; whitelisted functions only. |
| Attachments (14) | Implemented | Image uploads, local content-addressed storage, authenticated download, delete and the web uploader/lightbox. |
| MCP (19) | Implemented (partial) | Notification push (list-changed, progress, logging) is in; `subscribe` is still false. |
| Notifications (23) | Implemented (email pending) | In-app + webhook delivery; the email channel is modeled, never dispatched. |
| Events/integrations (24) | Implemented | Outbox, WebSocket hub and webhook fan-out with durable delivery records. |
| Views/search (26) | Partial | Saved views and board/list/calendar rendering with switching are wired; see COVERAGE 26 for what remains. |
| Performance (33) | Partial | Pooling, indexes and an opt-in API latency harness exist; no regression gate, and claims, outbox and subtree moves are unmeasured. |
| MCP rate limiting (29) | Done | Per-identity/session token bucket around `tools/call` on stdio and HTTP; `MCP_RATE_LIMIT_ENABLED/RPS/BURST`; structured `rate_limited` errors with retry hints. |
| Terminology/localization (3) | Partial | Map stored and served; the tenant locale drives web date and number formatting. No string translation, and the tenant timezone is not applied. |
| Acceptance scenarios (36) | Implemented (partial) | Automated suite exists, but PRD scenarios A-H remain manual. |

The full section-by-section verdict is in COVERAGE.md.

## Candidate directions

These are **ideas under consideration, not promises**. None is scheduled,
and each would need design review before implementation.

- **First-class agent token issuance.** Today an agent JWT must be minted with
  `scripts/mktoken` or by an operator holding the platform secret. A
  token-exchange or login-as-agent endpoint would close that gap. Rationale:
  usability and safer provisioning.
- **Attachment storage driver.** Wire the reserved local/S3 settings so
  attachments become real files, with quotas and access checks.
- **Observability extensions.** The metrics and tracing endpoints are
  delivered; dashboards, alert rules and a ratio sampler remain follow-ups.
- **Distributed MCP rate limiting.** The limiter is per process; share
  buckets across the fleet if deployments scale horizontally.
- **UI completions.** A component test runner for the web app, plus the
  remaining view/search polish tracked in COVERAGE 26.
- **Terminology plumbing.** Make the tenant terminology map drive labels
  throughout the UI, translate UI strings and apply the tenant timezone.
- **Row-level security as defense in depth.** The database notes describe RLS
  as viable without schema changes; today isolation is application-level.
- **Benchmarks and automated acceptance scenarios.** Extend
  `tests/performance` to claim races, outbox throughput and subtree moves, and
  turn the manual PRD scenarios A-H into repeatable end-to-end tests.
- **Cleaner production bootstrap.** Separate the demo seed from the schema
  migration path so a fresh production database cannot accidentally receive
  demo tenants (see the runbook's migration caveat).

The last item is a maintainer observation grounded in the current migration
runner, not a shipped decision.

## How priorities are decided

In practice: documented Partial rows first, then reproducible bug reports,
then proposed features with a willing contributor. There is no formal
roadmap process and no service-level commitment -- see
[SUPPORT.md](../SUPPORT.md).

## Proposing a direction

Open an issue with the feature request form in `.github/ISSUE_TEMPLATE/`.
Describe the problem, the users affected and what "done" would look like.
Small, well-scoped proposals with a test plan move fastest; see
[CONTRIBUTING.md](../CONTRIBUTING.md).
