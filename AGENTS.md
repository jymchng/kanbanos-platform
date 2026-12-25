# AGENTS.md -- Guidance for AI agents working on this codebase

This file is for AI agents (and humans pair-programming with them) that
modify KanbanOS itself. It maps the codebase, defines the "definition of
done" for common changes, and lists the PRD anti-patterns that this
implementation deliberately avoids. Read [docs/COVERAGE.md](docs/COVERAGE.md)
first to know what exists versus what is scaffolded.

## Golden rules

1. **Never hardcode product semantics.** No fixed node types, statuses, task
   types, or capability names in Go code. Everything user-visible comes from
   configuration documents (PRD anti-pattern 34.2).
2. **Never duplicate business logic across transports.** REST handlers and
   MCP tools are thin adapters over the same application services (34.7).
   If you find yourself copying validation into a handler or tool, stop and
   move it into the service.
3. **Never execute arbitrary code from configuration.** Guards, conditions,
   and automation actions are declarative, interpreted constructs with typed
   config (34.8). Adding a new guard means a new `GuardType` constant and a
   case in `EvaluateGuard`.
4. **Every query is tenant-scoped.** Repository methods take `tenantID` and
   filter on it. Authorization goes through the policy service, never
   ad-hoc checks in handlers.
5. **Long-running work never runs in HTTP handlers.** Use the worker and the
   event outbox.
6. **UI changes ship with screenshots.** Any change under `web/` (or another
   user-visible surface) must include visual evidence in the PR's
   Screenshots section -- before/after when fixing a bug. See "Screenshots
   for UI changes" below.

## Layout map

```
cmd/
  server/           composition root: builds repos -> services -> transports (no DI framework, PRD 27.4)
  worker/           background loop: outbox batches + due-date scan
  migrate/          migration runner; plain `up` applies every migration incl. the demo seed
  access-report/    read-only report of access that ends with scoped role resolution
  mcp-stdio/        stdio MCP process (same service composition as server)
internal/
  domain/<engine>/  pure models + invariants. Examples:
                      workflow/models.go  -- State, Transition, Guard, EvaluateGuard
                      event/models.go     -- event vocabulary + New()
  application/<engine>/  services; constructor-injected repo interfaces.
                      task/service.go     -- create/update/transition/claim (TxRunner)
                      agent/service.go    -- register, discover, delegate, executions
  infrastructure/postgres/  repositories + Store (pgx pool)
                      store.go            -- InTx (ambient tx via context), outbox
                      <engine>_repo.go    -- SQL, tenant-scoped
  transport/
    http/            handlers_*.go, server.go (route table), middleware.go,
                     respond.go (envelope), helpers.go
    websocket/hub.go subscriptions, replay, push
    mcp/             protocol.go (JSON-RPC + auth), tools.go (41 tools),
                     registry.go, resources.go (resources + prompts)
  shared/            errors, authx, hash, ctx, id, clock, pagination, validate
migrations/          000001_init.up.sql (schema), 000002_seed_demo.up.sql, 000003-000005 feature migrations
scripts/             mktoken (dev JWTs), genhash (PBKDF2 strings), foreign-references.sql, misplaced-nodes.sql
                     and incomplete-writes.sql (read-only reports)
tests/               integration/ (MCP protocol + stdio e2e); performance/ (opt-in API latency
                     harness); testdb/ (deployed-database guard); e2e/ planned
web/                 React + TypeScript SPA (Vite, strict TS) -- do not "fix" the backend to serve UI
```

## Where to add a domain (recipe)

Follow the existing engine packages exactly:

1. **Domain** -- `internal/domain/<engine>/models.go`: plain structs with JSON
   tags, domain constants, and any pure functions (e.g. guard evaluation).
   No imports from application/infrastructure.
2. **Application service** -- `internal/application/<engine>/service.go`:
   define a `Repository` interface (consumer-side, like
   `application/task/service.go` does), implement business rules, return
   `*apperrors.AppError` values from `internal/shared/errors`.
3. **Repository interface** -- declared in the application package; the
   postgres implementation satisfies it. Keep SQL tenant-scoped.
4. **Postgres repo** -- `internal/infrastructure/postgres/<engine>_repo.go`.
   Use the ambient-transaction pattern: accept `ctx` and read the tx via the
   store helper so operations compose inside `InTx` (see
   `docs/architecture/backend.md`).
5. **Transport handler** -- `internal/transport/http/handlers_*.go` plus a
   route line in `server.go`. Handlers decode, call one service method,
   and respond via the envelope helpers. Authorization: resolve the actor
   from `appctx`, then `policy.Enforcer`-style checks inside the service
   (`require(ctx, action, resource)` pattern).
6. **Wire it** -- add repo + service construction in `cmd/server/main.go`
   (and `cmd/mcp-stdio/main.go` if MCP should expose it). MCP tools go in
   `internal/transport/mcp/tools.go` under the appropriate capability group
   (A identity, C hierarchy, E boards, F workflows, G tasks, I agents,
   K search/catalogue).
7. **Migration** -- append a new `migrations/000NNN_*.up.sql` (+ `.down.sql`).
   Never edit `000001` or `000002`; they are applied and checksum-tracked by
   `cmd/migrate`.

## Conventions

- **Errors**: only `internal/shared/errors` (`NotFound`, `Validation`,
  `Conflict`, `InvalidTransition`, `ConcurrencyConflict`, ...). Transports map
  codes to HTTP status / JSON-RPC error data; never invent new error shapes.
- **Context**: propagate `ctx` everywhere; identity and workspace come from
  `internal/shared/ctx` (`appctx.IdentityFrom`, `appctx.WithWorkspaceID`).
  Never accept "actor id" as a tool/handler argument (PRD 19.4).
- **Transactions**: use `store.InTx(ctx, fn)`; the tx travels in the context,
  repos transparently join. Guard evaluation, task update, workflow instance,
  history, and event publish must share one tx (see `Service.Transition`).
- **Events**: publish via `OutboxPublisher.Publish` inside the same
  transaction. Add new event types to `domain/event/models.go`, not inline
  strings.
- **Authorization**: roles carry permission strings from the vocabulary in
  `domain/policy/models.go`; ABAC rules add conditions; memberships define
  scope (tenant/workspace/hierarchy_node/board). Decisions must be explainable
  (`Decision.Reason`, `MatchedRules`).
- **IDs and time**: `shared/id.NewID()`, `shared/clock.Now()`. Do not call
  `time.Now()` in services (testability).
- **Validation**: `shared/validate` for stable keys; configuration validators
  return `[]dconfig.Issue` with precise JSON paths.
- **Style**: `gofmt` clean, `go vet ./...` clean, tables in migrations mirror
  domain structs 1:1.

### Screenshots for UI changes

KanbanOS accepts screenshot attachments on tasks (`POST
/tasks/{id}/attachments`, multipart field `file` or JSON `data_base64`;
PNG/JPEG/WebP/GIF, max 10 MiB, magic-byte validated, content-addressed local
storage). The web task drawer exposes paste, drag-and-drop and a file picker,
a thumbnail strip, a lightbox and a copy-markdown action.

When an agent changes the UI:

1. Render the changed screen with headless Chromium and save the image
   somewhere durable (for committed evidence: `web/docs/screenshots/`).
2. Upload it to the task OR attach it to the PR's Screenshots section.
3. Reference it in the PR body as
   `![what changed](web/docs/screenshots/<file>.png)`.

A UI change without a screenshot is incomplete; backend-only changes say
"No UI change" in that section. Full contract:
[docs/api/attachments.md](docs/api/attachments.md).

## Commands

```bash
go build ./...                 # compile everything
go vet ./...                   # static checks (CI gate)
gofmt -l .                     # must print nothing
make test / make test-race     # go test (suite growing under internal/..., tests/)
make migrate                   # apply migrations (DATABASE_URL env or Makefile default)
make seed                      # demo seed (currently passes an undefined -seed; use make migrate)
make build                     # ./bin/{kanbanos-server,kanbanos-worker,kanbanos-migrate,kanbanos-mcp-stdio}
make mcp-stdio                 # run MCP stdio locally
cd web && npm ci && npm run build   # web typecheck + production build (CI gate)
```

## PRD anti-patterns to preserve (regression tripwires)

- **No hardcoded node types/statuses/task types**: if a diff adds string
  literals like `"todo"`, `"in_progress"`, or `"bug"` outside migrations/seed
  or tests, it is wrong. State keys like `"review"` appear only in seed
  configuration.
- **No duplicated business logic across transports**: MCP tools must not
  re-implement what `application/*` services do. The `stdioSearch` adapter in
  `cmd/mcp-stdio/main.go` is the accepted pattern (compose existing services,
  do not fork logic).
- **No arbitrary code execution from config**: guards/conditions/actions are
  enum-typed constructs. Reject anything that would `eval`, template-execute,
  or shell out based on a configuration document.
- **No actor identity from arguments**: identity comes only from the
  authenticated token context.
- **No framework creep**: dependencies are intentionally minimal
  (`pgx/v5`, `gorilla/websocket` only). Do not add ORMs, DI frameworks, or
  web frameworks without an explicit decision; see
  [docs/development/code-generation.md](docs/development/code-generation.md).
- **Do not "fix" the backend to serve the UI**: `web/` is a separate React
  SPA; keep `COVERAGE.md` truthful about what the UI actually does.

## Where documentation lives

Update docs in the same PR when behavior changes:
`docs/COVERAGE.md` (status), `docs/api/rest-api.md` (endpoints),
`docs/mcp/tools.md` (tool catalogue), `CHANGELOG.md` (user-visible changes).
