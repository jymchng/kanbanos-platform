# Testing Strategy

Honest status first: at v1.0.0 the repository contains **no committed
`*_test.go` files and no filled test directories** -- `make test` currently
passes trivially with zero tests. The platform was verified by a live
end-to-end smoke test against PostgreSQL (auth, boards, guarded workflow
transitions, optimistic concurrency, agent claim/execution lifecycle,
delegation, MCP over stdio and Streamable HTTP, audit trails). This document
describes the strategy and the tests being added under `internal/...` and
`tests/`.

## Layers

| Layer | Location | Scope | Status |
|-------|----------|-------|--------|
| Unit | `internal/domain/**`, `internal/application/**` (`*_test.go` beside the code) | pure logic: guard evaluation, merge rules, path math, condition trees, pagination | planned, being added |
| Integration | `internal/infrastructure/postgres`, `internal/application` with a real test database | repositories, TxRunner, outbox consume/publish, atomic claims, SKIP LOCKED concurrency | planned |
| MCP protocol | `internal/transport/mcp` | JSON-RPC lifecycle: initialize, tools/list, tools/call, resources, prompts, auth, batch requests, audit records | planned |
| HTTP | `internal/transport/http` | routing, envelope/error mapping, middleware auth + revocation | planned |
| E2E scenarios | `tests/e2e` | the PRD acceptance scenarios A-H (below) against a seeded stack | placeholders exist; planned |
| Performance | `tests/performance` | benchmarks: claim races, outbox throughput, subtree moves | placeholder |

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

When integration tests land, they will require `DATABASE_URL` pointing at a
test database (documented here once added). E2E scenarios will run against
`docker compose up postgres migrate server worker` + seeded data.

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

## CI gates (target)

1. `gofmt -l .` empty.
2. `go vet ./...` clean.
3. `go test -race ./...` green.
4. E2E scenarios green against a seeded compose stack.
5. golangci-lint (config present) -- advisory until enabled.
