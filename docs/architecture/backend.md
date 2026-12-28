# Backend Architecture and Conventions

The backend is idiomatic Go with a deliberately small dependency surface:
`pgx/v5` for PostgreSQL and `gorilla/websocket` for WebSockets. No ORM, no DI
framework, no web framework (PRD 27.4).

## Package conventions

- `internal/domain/<engine>`: plain structs with JSON tags, constants, and
  pure functions. Nothing imports application or infrastructure from here.
- `internal/application/<engine>`: services. Each declares the repository
  interface it needs (consumer-side interfaces, e.g. `task.Repository`),
  takes collaborators via constructor, and returns
  `*apperrors.AppError`.
- `internal/infrastructure/postgres`: pgx-based repositories plus the
  `Store` (pool, transactions, outbox). Repos implement the application
  interfaces.
- `internal/transport/*`: adapters. `http` uses Go 1.22+ pattern routing
  (`"POST /api/v1/tasks/{id}/transitions"`); `mcp` implements JSON-RPC 2.0
  manually; `websocket` is a hub around gorilla/websocket.
- `internal/shared`: `errors`, `authx`, `hash`, `ctx`, `id`, `clock`,
  `pagination`, `validate`.

## Context propagation

`context.Context` carries identity, workspace, and the ambient transaction:

- `appctx.IdentityFrom(ctx)` returns the authenticated identity
  (id, tenant, type) injected by HTTP middleware or MCP `AuthContext`.
  Identity is never passed as a function argument from transport data
  (PRD 19.4).
- `appctx.WorkspaceIDFrom(ctx)` reads the optional `X-Workspace-ID` header
  context.
- `store.InTx` stores the transaction handle in the context; repositories
  call `s.db(ctx)` which returns the tx if present, otherwise the pool.
  This is what lets guard evaluation, task updates, instance updates,
  history, and event publication share exactly one transaction (PRD 27.6).

## Error model

One canonical type: `internal/shared/errors.AppError{Code, Message, Details}`
with stable codes:

```
not_found | unauthorized | forbidden | validation_failed | conflict |
invalid_transition | configuration_invalid | tenant_mismatch |
concurrency_conflict | rate_limited | internal_error
```

- Constructors: `apperrors.NotFound(...)`, `apperrors.InvalidTransition(...)`,
  etc. Details carry structured context (e.g. failing guard reasons).
- `apperrors.Internal(format, args...)` keeps the text of an error among its
  args for the log and gives callers a plain message. `err.Error()` is the full
  text; anything sent to a caller uses `apperrors.PublicMessage(err)`. The
  request log and the MCP server log the full text with the request id.
- `apperrors.Is(err, code)` / `CodeOf(err)` for classification.
- Transports map codes once: HTTP to status + envelope
  (`{"data":{"error":{"code","message","details"}}}`), MCP to JSON-RPC error
  data. `validation_failed` for configuration carries
  `[]ValidationIssue{Path, Code, Message}` with JSON-path addresses.

## Transactions: TxRunner and the ambient tx

```go
err := s.store.InTx(ctx, func(tx context.Context) error {
    if err := s.repo.Update(tx, t, expectedVersion); err != nil { return err }
    if err := s.workflows.RecordTransition(tx, ...); err != nil { return err }
    return s.events.Publish(tx, devent.New(...))
})
```

- `InTx` begins a tx, puts it in the context, runs `fn`, commits or rolls
  back on error.
- Nested `InTx` calls join the outer transaction (the inner is a no-op join).
- Every service method that writes more than once, an event included, does so in
  one `InTx` block. A service without a `TxRunner` uses `InTx` of its repository.
  Return every error from the block: after a failed statement PostgreSQL refuses
  the rest of the transaction. Do slow work, such as hashing a password, before
  it.
- Deliberate exceptions: automation runs, whose actions are recorded one by one,
  and are not undone when a later one fails; notifications to several people,
  where one that fails must not take back the others; the bytes of an attachment,
  which are not in the database; and audit records, which are written after the
  operation.

## Background execution

Long-running work never runs in HTTP handlers (PRD 27.8):

- **Outbox consumption**: `worker` waits for a notification (or
  `WORKER_POLL_INTERVAL`) and calls `ConsumeNext(ctx, handler)` for up to 50
  events in a row. Each event is claimed with `SELECT ... FOR UPDATE SKIP
  LOCKED`, handled (automations, notifications, webhook queueing, agent event
  subscriptions) and marked published in one transaction, so stopping a worker
  repeats nothing (see [event-architecture.md](event-architecture.md)).
  Any number of workers can run concurrently.
- **Scheduled scans**: a 1-minute ticker runs the due-date scan (assignees
  of open tasks that are due within 24h, or became overdue in the last 24h, get
  one notification per due date; `due_date_approaching` and `due_date_exceeded`
  rules run once per card and due date in the same windows).
- **WebSocket push** happens in-process in the API server when events are
  published; replay is served from the outbox (`ReplaySince`).
- Webhook delivery is a named placeholder (see
  [docs/COVERAGE.md](../COVERAGE.md) section 24).

## Dependency injection: explicit composition

`cmd/server/main.go` is the single composition root: repos constructed
first, then services with explicit constructor arguments, then transports.
`cmd/mcp-stdio` and `cmd/worker` compose the subsets they need. Adding a
service means editing these roots -- intentional, so the object graph is
always readable in one file.

## Code generation notes

The codebase is written to be code-generation friendly without depending on
it today:

- Repository SQL mirrors domain structs 1:1 with explicit column lists --
  a [sqlc](https://sqlc.dev) setup can be introduced per-package later
  (see [docs/development/code-generation.md](../development/code-generation.md)).
- Request/response payloads are plain maps/structs with JSON tags; the
  hand-written OpenAPI 3.0 spec lives at `api/openapi/openapi.yaml` and can
  be regenerated from the route table in `transport/http/server.go`.
- Dependency minimality is a constraint, not an accident: it keeps builds
  hermetic, reviewable, and makes generation an option rather than a
  necessity.

## Style gates

- `gofmt -l .` must be empty; `go vet ./...` clean.
- A trigger on `tasks` (migration `000063`) cancels an agent's open execution
  when the agent is taken off the card or the card is cancelled, archived or
  deleted, so no writer of cards has to know about executions. Lock order:
  agent profile, card, execution; only a claim locks the profile.
- Tables and columns in `migrations/000001_init.up.sql` mirror domain
  structs; new columns require a new migration, never edits to 000001/000002.
- Time via `clock.Now()`; IDs via `id.NewID()`; no `time.Now()` in services.
