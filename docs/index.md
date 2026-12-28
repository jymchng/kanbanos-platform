# KanbanOS Documentation

This is the index of the `docs/` tree. Start with the
[architecture overview](architecture/overview.md) for the shape of the
system, the [REST reference](api/rest-api.md) or
[MCP overview](mcp/overview.md) for the interfaces, and
[COVERAGE.md](COVERAGE.md) for the honest, section-by-section status.

Project-level documents live outside this directory:
[README](../README.md), [AGENTS](../AGENTS.md),
[CONTRIBUTING](../CONTRIBUTING.md), [CHANGELOG](../CHANGELOG.md),
[SECURITY](../SECURITY.md), [SUPPORT](../SUPPORT.md) and
[CODE_OF_CONDUCT](../CODE_OF_CONDUCT.md).

## Architecture

| Page | What it covers |
|------|----------------|
| [overview](architecture/overview.md) | Modular-monolith shape, layers, the 16 engines, request flows, process model |
| [backend](architecture/backend.md) | Go package conventions, context propagation, errors, transactions, background work |
| [domain model](architecture/domain-model.md) | Configuration vs operational records; per-engine models and invariants |
| [configuration engine](architecture/configuration-engine.md) | Definitions, immutable versions, inheritance/merge, validators, publication hooks, import/export |
| [hierarchy engine](architecture/hierarchy-engine.md) | Schema documents, generic nodes, materialized paths, subtree moves |
| [workflow engine](architecture/workflow-engine.md) | States, transitions, the nine guards, instances and history |
| [policy engine](architecture/policy-engine.md) | RBAC + ABAC + membership scopes, explainable decisions |
| [event architecture](architecture/event-architecture.md) | Transactional outbox, `SKIP LOCKED` consumption, WebSocket hub and replay |
| [frontend](architecture/frontend.md) | The React + TypeScript SPA under `web/`: structure, navigation, board, collaboration UI |

## API

| Page | What it covers |
|------|----------------|
| [REST reference](api/rest-api.md) | Every `/api/v1` endpoint group with shapes and examples |
| [authentication](api/authentication.md) | JWT claims, login, credential types, revocation, workspace header |
| [authorization](api/authorization.md) | Permission vocabulary, roles, scopes, ABAC conditions, decision algorithm |
| [attachments](api/attachments.md) | Image upload/download, storage keys, dedup reference counting and web UI affordances |
| [concurrent updates](api/concurrent-updates.md) | What happens when two people or agents save the same record, for every update in REST and MCP |
| [cancellation](api/cancellation.md) | Cancelling a card with a reason, cancelled-state handling, restore |
| [agent mentions and inbox](api/agent-inbox.md) | `@username` resolution, notification delivery, inbox filters and counts |
| [agent events](api/agent-events.md) | Agent event subscriptions, replayable/ackable deliveries and the live console |
| [agent messaging](api/agent-messaging.md) | Endpoint registry, agent-to-agent messages, topics, direct-connection tickets |

The machine-readable contract is
[`api/openapi/openapi.yaml`](../api/openapi/openapi.yaml).

## MCP

| Page | What it covers |
|------|----------------|
| [overview](mcp/overview.md) | Capabilities, the 35-tool catalogue by capability group, design principles, transports |
| [setup](mcp/setup.md) | Obtaining a token, stdio and Streamable HTTP client configuration |
| [authentication](mcp/authentication.md) | Session auth, tenant context, revocation, rate-limit reality |
| [tools](mcp/tools.md) | Per-tool inputs, summaries and error semantics |
| [resources](mcp/resources.md) | `platform://` resources and templates |
| [prompts](mcp/prompts.md) | The six server-side prompts and their arguments |
| [examples](mcp/examples.md) | Worked discover/claim, execute-with-guards and delegate transcripts |

## Development

| Page | What it covers |
|------|----------------|
| [setup](development/setup.md) | Prerequisites, environment variables, make targets, seed inventory |
| [testing](development/testing.md) | Test layers, what exists today, running the suite, PRD scenarios A-H |
| [database](development/database.md) | Schema areas, JSONB rules, indexes, tenant isolation, migrations |
| [code generation](development/code-generation.md) | Minimal-dependency stance, where sqlc/OpenAPI generation could slot in |
| [CI](CI.md) | Workflow triggers, jobs and required checks |

## Deployment

| Page | What it covers |
|------|----------------|
| [docker](deployment/docker.md) | Root and web image builds, compose services, running the stack |
| [production](deployment/production.md) | Topology, reverse proxy, scaling, backups, secrets, observability |
| [configuration](deployment/configuration.md) | Complete environment-variable and CLI-flag reference |
| [backup and recovery](deployment/backup-and-recovery.md) | `pg_dump` strategy, PITR note, quarterly restore drill |

## Operations

| Page | What it covers |
|------|----------------|
| [runbook](operations/runbook.md) | Deploy, migrate, health checks, common failures, backups, scaling, release checklist |
| [observability](operations/observability.md) | Prometheus metrics catalogue, OTLP tracing, propagation and span catalogue |
| [limiting who reads cards](operations/limited-reading.md) | For administrators: the tenant setting that limits reading to roles, its preview, what it does not limit |
| [agent bridge](operations/agent-bridge.md) | One local Unix socket per agent session for messages and event pushes; local protocol, direct vs relayed routing, a two-machine example |
| [multi-agent collaboration experiment](operations/multi-agent-collaboration-experiment.md) | A recorded three-agent run coordinated only through the board |

## Reference

| Page | What it covers |
|------|----------------|
| [COVERAGE](COVERAGE.md) | PRD section 1-37 status: the delivery's honesty contract |
| [FAQ](FAQ.md) | Short answers to common questions |
| [GLOSSARY](GLOSSARY.md) | The vocabulary used in code, APIs and docs |
| [RELEASES](RELEASES.md) | Release history and tag scheme |
| [ROADMAP](ROADMAP.md) | What shipped, known gaps and candidate directions |
