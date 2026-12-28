# Testing Strategy

Honest status: the suite is real but uneven. There are 232 top-level Go test
functions in 34 `*_test.go` files across 23 package directories -- unit and
application tests beside the code, plus MCP protocol and stdio end-to-end
tests under `tests/integration/`. The web app has a Vitest runner with four
component/performance tests (`npm test` in `web/`), which CI does not run yet.
CI runs `gofmt`, `go vet`, `go build`,
`go test ./...`, applies migrations against PostgreSQL 16, runs the
integration test with `KANBANOS_INTEGRATION=1`, and builds the web app. The
web app has no automated component tests (manual checklists live in
`web/docs/`), and PRD acceptance scenarios A-H remain manual. What each
package test covers is tabulated in [tests/README.md](../../tests/README.md).

## Layers

| Layer | Location | Scope | Status |
|-------|----------|-------|--------|
| Unit | `internal/domain/**`, `internal/application/**`, `internal/shared/**` (`*_test.go` beside the code) | pure logic: guard evaluation, merge rules, path math, condition trees, pagination, mentions, threads, reviews, handoffs, presence | implemented |
| Integration | `internal/infrastructure/postgres`, `internal/application` with a real test database | repositories, TxRunner, outbox consume/publish, atomic claims, SKIP LOCKED concurrency | implemented (opt-in `KANBANOS_INTEGRATION=1`) |
| MCP protocol | `tests/integration/mcp_protocol_test.go` | JSON-RPC lifecycle: initialize, tools/list, tools/call, resources, prompts, auth, batch requests, audit records | implemented (in-memory fakes) |
| MCP stdio E2E | `tests/integration/mcp_stdio_test.go` | real binary against seeded Postgres, guarded by `KANBANOS_INTEGRATION=1` | implemented (opt-in) |
| Repository SQL smoke | `tests/integration/repository_sql_test.go` | every exported repository method called once with placeholder arguments in a rolled-back transaction; fails on SQLSTATE class 42 (bad column, operator or syntax) | implemented (opt-in) |
| Repository tenant sweep | `tests/integration/repository_tenant_test.go` | every repository method that takes a tenant called with the ids of another tenant's rows (one row per table, `testdata/tenant_sweep.sql`): no row of that tenant changes, and the answer is the one for an unknown id. The owner's call is the control. The test lists the methods without a tenant, those it cannot prove, and those that store a reference | implemented (opt-in) |
| HTTP | `internal/transport/http` | routing, envelope/error mapping, middleware auth + revocation | implemented |
| Web (Vitest) | `web/src/**/*.test.{ts,tsx}` | board, admin, shell, graph, accessibility and render-performance suites | implemented; runs in the CI Web build job |
| E2E scenarios | `tests/e2e` | the PRD acceptance scenarios A-H (below) against a seeded stack | not created; planned |
| Performance | `tests/performance` | hot API paths over HTTP: board snapshot, lists, search, transition ([harness](api-performance.md)); claim races, outbox throughput and subtree moves are planned | implemented (opt-in, not in CI) |

Principles:

- Unit tests must not need a database; that is why services take
  `clock.Now()` via the shared clock and repos are interfaces.
- Integration tests use a disposable database (compose service or temp
  database) and run migrations from `migrations/` -- the same artifacts as
  production.
- No test may hardcode state keys or node types outside seed/fixture
  configuration ([AGENTS.md](../../AGENTS.md) anti-pattern rule).

## Running

```bash
make test          # go test ./...
make test-race     # race detector (claims, hub, sessions)
make vet           # static analysis gate
make lint          # golangci-lint (config in .golangci.yml)
```

Benchmarks are opt-in and need the integration database too; see
[benchmarks](benchmarks.md) for the task-list pagination benchmark and its
recorded output, and the [API performance harness](api-performance.md) for
latency percentiles of the hot API paths.

The integration test under `tests/integration/` is opt-in: set
`KANBANOS_INTEGRATION=1` and point it at a seeded PostgreSQL (CI applies
migrations first). Without it the stdio test skips, so `go test ./...` needs
no database. E2E scenarios will run against
`docker compose up postgres migrate server worker` + seeded data.

## Everyday smoke test

One command does ten everyday tasks in Chromium against the real server: create a
card, find it with Ctrl K, comment, attach an image, link, move, assign, filter,
accept in triage, open the notifications. It also fails on a page error or a 5xx
answer.

```bash
createdb smoke     # a throwaway database; the test writes to it
cd web && npm ci
DATABASE_URL="postgres://kanbanos:kanbanos@localhost:5432/smoke?sslmode=disable" npm run smoke
dropdb smoke
```

It builds the server and the web app, applies the migrations, starts both on free
ports and stops them at the end. It needs Go, Node 22.12 or later and Chromium or
Chrome; set `CHROME_PATH` if it is not found. `SMOKE_DIST=dist` uses a finished web
build. A failed task leaves a picture in the temporary directory. The worker is not
started, so the delivery of notifications is not covered.

Run it before a release. It is not a CI gate.

## E2E acceptance scenarios A-H (from the PRD)

Design intent for `tests/e2e`, each expressed as REST/MCP calls against the
seed:

- **A. Conventional software org (acme)** -- login as alice; create nodes
  under the engineering schema; create a bug with attributes; move it
  backlog > ready > implementation; verify board snapshot column placement
  and WIP counters.
- **B. Research org (helix)** -- same operations on Program > Laboratory >
  Experiment vocabulary, proving zero code differences between hierarchies.
- **C. Guarded transitions** -- attempt `submit_review` without `pr_url`
  (expect `invalid_transition` + guard reason), set the attribute, retry
  (expect success), verify history rows.
- **D. Optimistic concurrency** -- two writers update one task; the stale
  `expected_version` loses with `concurrency_conflict`.
- **E. Agent claim race** -- two agents claim one unclaimed task; exactly
  one succeeds; the loser gets `concurrency_conflict`; winner's execution
  record exists; concurrency limits eventually return `forbidden`.
- **F. Delegation** -- coordinator delegates to a capability-matched agent;
  record is auditable; delegate completes with output refs.
- **G. Events and automation** -- transition fires `task.transitioned`; an
  automation adds a tag; websocket client receives the event; replay since a
  sequence re-delivers.
- **H. Policy** -- viewer denied transition (explainable `forbidden`);
  node-scoped membership grants subtree access; revoked credential rejects
  the next request immediately.

## What the smoke test already proved (mapped to A-H)

A, B, C, D, E, F, G, H were exercised manually/livestream in the v1.0.0
verification run described in
[docs/COVERAGE.md](../COVERAGE.md) section 36. Automated regression suites
are the remaining work; the design above is the contract for them.

## CI gates (current)

1. `gofmt -l .` empty.
2. `go vet ./...` clean.
3. `go build ./...` and `go test ./...` green.
4. Migrations applied to PostgreSQL 16, then `KANBANOS_INTEGRATION=1 go test
   ./tests/integration/...`.
5. `cd web && npm ci && npm run typecheck && npm run lint && npm run build &&
   npm test` (the `Web build` job).
6. golangci-lint runs advisory (`continue-on-error` in `.github/workflows/ci.yml`).

E2E scenarios A-H are still to be added.
