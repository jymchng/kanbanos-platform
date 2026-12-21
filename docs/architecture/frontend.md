# Frontend Architecture (Concept)

Honest status first: **the web UI is not implemented yet.** The `web/`
directory is an empty placeholder; the compose `web` service and the
`make web-*` targets exist but cannot build until the frontend lands
([docs/COVERAGE.md](../COVERAGE.md), sections 21/28). This document records
the intended design so the future implementation and the backend stay
aligned. Everything below describes a plan, not shipped code.

## Intended stack and structure

React 18 + TypeScript + Vite (Node 20), with a thin API client generated or
hand-written against [docs/api/rest-api.md](../api/rest-api.md). Layout:

```
web/
  src/
    api/          REST + WebSocket clients, envelope/error handling
    app/          router, layout shell, providers (auth, config, terminology)
    features/     one folder per area: boards, tasks, hierarchy, config,
                  admin, agents, notifications, audit
    components/   shared UI primitives
    lib/          attribute-type renderers, form schema compiler
```

## Configuration-driven navigation

The shell must not hardcode "Projects > Boards". The hierarchy schema for
each workspace (from `/hierarchy-schemas/{id}/node-types`) defines which node
types exist, their labels, icons, and whether they are containers or boards.
The sidebar renders the workspace's actual node tree
(`/hierarchy/search`, `/hierarchy-nodes/{id}/children`) and a "Boards" entry
for nodes of board types. When a tenant says Program > Laboratory >
Experiment, the UI must show exactly that, with no engineering involvement.

## Terminology

Tenant config carries a terminology map (e.g. `{"task": "Task", "board":
"Board", "project": "Project"}`). A `TerminologyProvider` resolves display
labels everywhere; raw API strings (`task`, `board`) are keys, never
rendered text.

## Dynamic forms

Task types and entity types define attribute schemas
(`type, required, default_value, validation, options, section, ...`). Forms
are compiled from these schemas at runtime:

- One renderer per attribute type (text, long_text, rich_text, integer,
  decimal, boolean, date, datetime, duration, url, email, phone,
  single_select, multi_select, user_reference, agent_reference,
  entity_reference, file_attachment, json, formula, rating, currency).
- `required` + `validation` produce client-side checks; the server remains
  the authority (`validation_failed` responses render inline).
- `formula` attributes are computed by the server (typed AST with
  whitelisted functions, dependency-checked); the client renders the
  computed value read-only and never evaluates expressions itself.
- Sections map to form panels; `read_only` and `sensitivity` control
  rendering.

## Board interactions

- The board view consumes `GET /boards/{id}/snapshot`: columns come from the
  board definition; cards carry `state_key`, `position`, `version`.
- Column membership is by `state_keys` -- a column may show several workflow
  states; WIP usage/limits come pre-computed (`wip_usage`, `over_limit`).
- Drag-and-drop means a workflow **transition**: pick a transition whose
  `to` state matches the target column. If several transitions qualify, the
  UI offers them (via `GET /tasks/{id}/transitions`). A guard failure
  (`invalid_transition` with guard reasons) is rendered as an inline,
  explainable rejection -- the UI never reimplements guard rules.
- Optimistic concurrency: writes send the card's `version`;
  `concurrency_conflict` triggers a reload-and-retry prompt.
- Swimlanes are driven by `swimlanes.mode`/`field_key` from the definition.
- Live updates come from the WebSocket hub: subscribe to
  `{types:["board"], ids:[boardId]}` and apply `task.*` events.

## What the UI can rely on

- Enveloped responses (`{"data","meta"}`) and the stable error-code list.
- MCP is not a UI dependency: humans use REST/WS; agents use MCP. The UI
  should surface agent activity (executions, delegation) through the REST
  agent endpoints and events.
- Nothing in the backend serves HTML; the UI is a separate SPA talking to
  `/api/v1` (proxy in dev, reverse proxy in production).
