# Releases

The current release is **1.5.0** of 2026-12-28 (see
[CHANGELOG.md](../CHANGELOG.md)). Read its upgrade notes before you upgrade
from an earlier release.

This repository was imported as a 1.0.0 snapshot on 2026-12-21: it preserves the
delivered state of the project as a single tree rather than the original
development history. There is no earlier release in this repository. Changes
merged after a release are in the changelog's Unreleased section until the next
one.

## Release history

| Version | Date | Highlights |
| --- | --- | --- |
| 1.5.0 | 2026-12-28 | Failed notifications, rules and webhooks are tried again and shown to administrators, ready-made automation rules, a fast analytics report, and React 19. |
| 1.4.0 | 2026-12-28 | Whoever is assigned to a new card is told, notifications name their card, priority and due date in the card panel, and large boards that read much less. |
| 1.3.0 | 2026-12-28 | Search every card with Ctrl K, faster everyday steps, an optional limit on who reads which cards, alerts that are tried again, and no hang with many open tabs. |
| 1.2.0 | 2026-12-25 | Recurring cards, automation rules on WIP limits, access and recipients picked by name, the server's reason on refused changes, all-or-nothing writes, indexed text search, faster analytics and working task list filters. |
| 1.1.0 | 2026-12-25 | Everything merged since the snapshot: mentions, inbox, threaded comments, reviews and handoffs, saved views and calendar, card cancellation, webhooks, metrics and tracing; roles that stay in their scope and tenant checks on every id in a request; automation rules that can be edited, retried and previewed; working moves in the hierarchy; faster boards, search and stale-card scans; an app that is easier to use by keyboard and screen reader. |
| 1.0.0 | 2026-12-01 | Initial implementation of the KanbanOS PRD: a fully configurable, AI-agent-first work orchestration platform delivered as a Go modular monolith with PostgreSQL, REST + WebSocket + MCP transports, and demo seed data for two tenants (`acme`, `helix`). Includes the configuration, hierarchy, workflow, task, board, policy, agent and automation engines; 34 MCP tools over stdio and Streamable HTTP; and a React 18 web UI. Verified by a live smoke test (auth, boards, guarded workflow transitions, optimistic concurrency, agent claim/execution lifecycle, delegation, MCP over stdio and Streamable HTTP, audit trails). Remaining gaps are documented in [COVERAGE.md](COVERAGE.md). |

## Tag scheme

Except for `v1.1.0`, `v1.2.0`, `v1.3.0`, `v1.4.0` and `v1.5.0`, the tags listed below point at the **same snapshot
commit**, because this repository preserves a single
delivered snapshot rather than a replayed history. The phase and component
tags are annotated markers for navigation -- they indicate which part of the
platform a reader is looking at -- not separate historical trees with their
own content.

| Tag | Meaning |
| --- | --- |
| `v1.5.0` | The 1.5.0 release, on the commit it was built from. |
| `v1.4.0` | The 1.4.0 release, on the commit it was built from. |
| `v1.3.0` | The 1.3.0 release, on the commit it was built from. |
| `v1.2.0` | The 1.2.0 release, on the commit it was built from. |
| `v1.1.0` | The 1.1.0 release, on the commit it was built from. |
| `v1.0.0` | The 1.0.0 release. |
| `kanbanos-v1.0.0` | The platform as a whole at 1.0.0. |
| `mcp-v1.0.0` | The MCP server component at 1.0.0 (34 tools then; 35 on current main), resources, prompts; stdio and Streamable HTTP. |
| `rest-api-v1.0.0` | The REST API component. |
| `websocket-v1.0.0` | The WebSocket transport component (typed subscriptions, replay). |
| `web-v1.0.0` | The React web UI component. |
| `docs-v1.0.0` | The documentation set. |
| `seed-acme-v1` | The `acme` demo seed tenant (software organization). |
| `seed-helix-v1` | The `helix` demo seed tenant (research organization). |
| `phase-1-foundation` | Phase 1: Go module, shared packages, PostgreSQL store, migrations, composition root. |
| `phase-2-tenancy-identities-memberships` | Phase 2: tenants, workspaces, identities, credentials, memberships. |
| `phase-3-configuration-engine` | Phase 3: versioned configuration definitions, validators, inheritance, import/export. |
| `phase-4-hierarchy-engine` | Phase 4: node types, relationship rules, materialized paths, subtree moves. |
| `phase-5-workflow-engine` | Phase 5: declarative workflows, guarded transitions, transition history. |
| `phase-6-task-engine` | Phase 6: task types, attribute schemas, optimistic concurrency, relationships, comments. |
| `phase-7-boards-and-views` | Phase 7: board definitions, columns, swimlanes, WIP limits, snapshots, saved views. |
| `phase-8-policy-engine` | Phase 8: roles, ABAC rules, scoped memberships, explainable decisions. |
| `phase-9-agents-as-first-class-participants` | Phase 9: agent profiles, atomic claims, delegation, executions, agent-facing API. |
| `phase-10-events-automation-mcp` | Phase 10: outbox events, WebSocket hub, automations, notifications, audit, MCP server. |

Phase tags follow the phase headings in CHANGELOG.md. Adding one backfills
markers over the snapshot; it does not create a separate version of the code.
