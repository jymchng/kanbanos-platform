# FAQ

Short answers to the questions that come up most often. Every answer
describes this implementation; where a feature is partial, it says so and
points at [COVERAGE.md](COVERAGE.md). The [GLOSSARY.md](GLOSSARY.md) defines
the vocabulary.

## What is KanbanOS?

A configurable, AI-agent-first work orchestration platform: a Go modular
monolith backed by PostgreSQL, with REST, WebSocket and Model Context
Protocol (MCP) transports. Hierarchy, workflows, task and entity types,
boards, terminology and automations are configuration documents, not
hardcoded product semantics. See [README.md](../README.md) and
[architecture/overview.md](architecture/overview.md).

## Do I need PostgreSQL?

Yes. PostgreSQL is the single system of record for domain data,
configuration, the event outbox and MCP audit records; there is no SQLite or
in-memory mode. PostgreSQL 16 is what the compose file and documentation
target. You do not need Redis or a message broker: `REDIS_URL` is reserved and
unused, and events use the transactional outbox in PostgreSQL.

## What does "fully configurable" mean in practice?

Node types and parent-child rules, workflow states and transitions, task
types and attribute schemas, entity types, board definitions, terminology,
automations and policy rules all come from versioned configuration documents.
What stays in Go is the interpreter: validators, guard evaluation, merge and
authorization logic. A configuration document never executes arbitrary code.
See [architecture/configuration-engine.md](architecture/configuration-engine.md).

## What is the difference between acme and helix?

The seed data, not the code. `acme` demonstrates a software organization
(Federation > Organization > Department > Team > Project > Board) and
`helix` a research organization (Program > Laboratory > Experiment > Dataset
> Analysis > Workboard), each with its own workflow, task types and
terminology. The same binaries serve both; demo data is migration
`000002_seed_demo`.

## How does multi-tenancy work?

Every record carries `tenant_id`, and repositories filter on the tenant from
the authenticated token's `tid` claim -- never from request data. The optional
`X-Workspace-ID` header narrows context but never widens access. PostgreSQL
row-level security is not enabled; isolation is application-level scoping plus
audit trails. See [development/database.md](development/database.md).

## How does authentication work?

All transports share HS256 platform JWTs signed with `AUTH_SECRET`: claims
`sub`, `tid`, `typ`, `jti`, `iat`, `exp` (24 hours). `POST /api/v1/auth/login`
issues them for human password credentials. Every request also checks that
the credential referenced by `jti` is active, so revocation is immediate.
Details: [api/authentication.md](api/authentication.md).

## How do agents authenticate?

An agent is an identity of type `agent` with an agent profile. An
`agent_token` credential stores a PBKDF2 hash of a random secret, but
transports do not accept that raw secret as a bearer token: they need a JWT
whose `jti` references the active credential. Today that JWT comes from
`scripts/mktoken` or an operator holding the platform secret; there is no
agent login or token-exchange endpoint yet ([COVERAGE.md](COVERAGE.md)).

## What keeps an agent from claiming everything?

Claims are atomic conditional updates on `version` and "unassigned", and the
agent service checks `max_concurrent_tasks`, `max_concurrent_executions` and
`max_active_delegations`. Task types can require capabilities, and the policy
engine can deny claims by capability or identity type. A lost race returns
`concurrency_conflict`, a reached limit `conflict` and a missing capability
`forbidden`.
Executions and delegations are recorded for audit.

## What is a guard?

A declarative check attached to a workflow transition. The nine types are
`field_exists`, `field_equals`, `field_not_equals`, `field_not_empty`,
`tag_present`, `approval_count_met`, `subtasks_in_state`, `actor_is_assignee`
and `agent_artifact_present`. `EvaluateGuard` interprets them; no user code
runs, and unknown types fail closed. See
[architecture/workflow-engine.md](architecture/workflow-engine.md).

## What happens when a guard fails?

The transition is rejected with the `invalid_transition` error, including
human-readable reasons (for example `required field pr_url is missing`). The
REST transport maps that code to HTTP 400; the task state is unchanged and no
history row is written. Fix the underlying attribute or condition rather than
bypassing the workflow.

## How do workflows relate to boards?

Boards project workflow states. A board column declares one or more
`state_keys`, and a card's column is derived from its `state_key`; workflows
never mention boards. Dragging a card is executing a transition whose target
state maps to the column, so guards still apply. Board snapshots also compute
per-column WIP usage and over-limit flags.

## Can I change a workflow after tasks are running?

Yes. Publish a new configuration version. Tasks pin `workflow_key` and
`workflow_version` at creation, so in-flight tasks keep validating against the
version they started on; new tasks pick up the new one. Published versions are
immutable -- editing creates a new draft.

## What is optimistic concurrency here?

Mutable resources carry a `version`. Updates must send `expected_version`;
a stale write fails with `concurrency_conflict` (HTTP 409) and the current
version in the details. This is used by tasks, claims and agent execution
updates.

## Is there a web UI?

Yes: a React 19 + TypeScript app under `web/` (Vite, strict TypeScript, Tailwind, Reading Room design). It covers config-driven navigation, the board with drag-and-drop, keyboard moves, filters and saved views, a calendar view, the task list and task detail drawer with threaded comments, the notification center, the agent dashboard and review queue, designers, admin and settings. [COVERAGE.md](COVERAGE.md) row 21 lists what is wired. Manual UI checklists live in `web/docs/`. The backend never serves HTML; the UI is a separate SPA talking to `/api/v1`.

## What MCP capabilities exist?

62 tools in capability groups A (identity), C (hierarchy), E (boards),
F (workflows), G (tasks), I (agents), J (agent messaging), K (search/catalogue),
L (inbox), M (reviews and handoffs), N (presence and agent events) and
O (filing cards); read-only
resources under `platform://...`; and 6 prompts. Transports are stdio and
Streamable HTTP; the server can also push list-changed, progress and logging
notifications (resource `subscribe` is still false). See
[mcp/overview.md](mcp/overview.md).

## Does MCP duplicate the REST API?

No. MCP tools are thin adapters over the same application services REST uses;
authorization, guards, validation and concurrency live below both transports.
MCP is also narrower: it exposes work-oriented tools, not configuration or
administration, which stay on REST.

## How do I run it quickly?

With Docker Compose for Postgres plus the binaries:

```bash
docker compose up -d postgres
make build
./bin/kanbanos-migrate -database "postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable" up
AUTH_SECRET=dev-secret-change-me ./bin/kanbanos-server
# optional: worker + web UI in other shells
AUTH_SECRET=dev-secret-change-me ./bin/kanbanos-worker
make web-install && make web-dev
```

Then log in as `alice` / `password123` in tenant `acme`. The compose `migrate`
service and `make seed` pass a `-seed` flag the current runner does not define
-- see [operations/runbook.md](operations/runbook.md) for working commands.

## How do I deploy it for real?

Build the image, run migrations once as a release step, run N stateless API
servers and N workers behind a TLS reverse proxy, and back up PostgreSQL.
Compose is a development/staging convenience. Start with
[deployment/docker.md](deployment/docker.md),
[deployment/production.md](deployment/production.md) and the
[runbook](operations/runbook.md).

## What is not implemented yet?

Documented gaps: the email notification channel and MCP resource subscribe.
Metrics/tracing, webhook delivery, server-initiated MCP notifications, the
calendar view, saved views, attachment storage, formula attribute evaluation
and the explicit MCP rate limiter are implemented (Prometheus `/metrics` and
OTLP tracing, see [operations/observability.md](operations/observability.md)).
The automated suite exists, but PRD acceptance scenarios A-H are still manual.
[COVERAGE.md](COVERAGE.md) is the honest, section-by-section verdict.

## Can I extend it with a new engine or tool?

Yes, at compile time: follow the domain recipe in
[CONTRIBUTING.md](../CONTRIBUTING.md) or [AGENTS.md](../AGENTS.md) (domain,
service, repository, transport, wiring, migration), and add MCP tools in
`internal/transport/mcp/tools.go`. There is no runtime plugin system or
generic "execute arbitrary action" tool.

## What license is it under?

MIT -- see [LICENSE](../LICENSE).
