# KanbanOS Test Suite

All tests use the Go standard library only (no external assertion libraries,
no new module dependencies). Test files live next to the code they exercise
(white-box fakes are declared inside the `*_test.go` files themselves) plus
this `tests/` directory for cross-cutting integration coverage.

## Running everything

```sh
export PATH=/home/z/tools/go/bin:$PATH
cd <repo root>
go test ./...
```

`go test ./...` runs all unit and application-layer tests. The end-to-end
stdio test in `tests/integration/mcp_stdio_test.go` is **skipped by default**;
it only runs when the integration environment is enabled, so the default run
never needs a database.

Vet / formatting checks:

```sh
go vet ./...
gofmt -l .
```

## Integration tests (opt-in)

`tests/integration/` contains four files:

- `mcp_protocol_test.go` — pure protocol test. It drives
  `internal/transport/mcp.Server` directly (`HandleJSONRPC`, `AuthContext`)
  with in-memory fakes. **No database required** — it runs in the default
  `go test ./...` pass.
- `mcp_stdio_test.go` — full end-to-end test. It builds `./cmd/mcp-stdio`
  with the pinned Go toolchain, launches it, and drives the MCP JSON-RPC
  conversation (`initialize`, `tools/list`, `tools/call get_my_identity`)
  over stdin/stdout. It requires a **live PostgreSQL with migrations and the
  demo seed applied**, and is guarded by an environment variable:

- `performance_test.go` — idle worker transaction rate and wake-up latency
  (real worker binary), the `LISTEN` helper and the board activity feed. Same
  requirements as the stdio test; no other worker may use the database.
- `query_budget_test.go` — statement-count budgets for the board activity
  feed and the auth middleware path, using a counting `pgx.QueryTracer`, plus
  the activity-feed benchmark. Same requirements as the stdio test.

```sh
export PATH=/home/z/tools/go/bin:$PATH
export KANBANOS_INTEGRATION=1
# Required: an explicit throwaway database with the migrations (and demo seed
# where noted) applied, e.g. `kanbanos_it`. The suite refuses a database named
# `kanbanos` unless KANBANOS_ALLOW_DEPLOYED_DB=1 is set, so it cannot silently
# write into the deployed dev database.
export DATABASE_URL='postgres://kanbanos:kanbanos@127.0.0.1:5432/kanbanos_it?sslmode=disable'
go run ./cmd/migrate -database "$DATABASE_URL" up
go test ./tests/integration/... -v
```

`tests/performance` is the opt-in latency harness for the hot API paths; it
creates and drops its own database. See
[docs/development/api-performance.md](../docs/development/api-performance.md).
Both packages take their database from the guard in `tests/testdb`.

Every test that creates rows registers `t.Cleanup` to remove them, including
the MCP cancel/reopen card (workflow instance/history, events, audit,
notifications and the task itself).

The stdio test mints a JWT in-process (`internal/shared/authx.IssueToken`)
for the seeded `atlas` agent identity (sub
`a2000000-0000-4000-8000-000000000001`, tenant
`a0000000-0000-4000-8000-000000000001`, credential
`c1000000-0000-4000-8000-000000000011`) and asserts:

- `initialize` answers with `protocolVersion 2024-11-05`,
  `serverInfo.name == "kanbanos"` and a session id,
- `tools/list` exposes at least 30 tools (62 in the current build),
- `tools/call get_my_identity` returns the authenticated agent
  (`type: "agent"`, username `atlas`).

Timeouts: the whole stdio scenario runs under a 30s context; each reply read
aborts after 20s of silence.

## What each package test covers

| Package | File | Focus |
| --- | --- | --- |
| `internal/shared/authx` | `token_test.go` | Issue/parse roundtrip, expiry, signature tampering, malformed tokens, Bearer parsing, token fingerprints |
| `internal/shared/hash` | `hash_test.go` | PBKDF2 roundtrip, wrong secrets, salt uniqueness, encoded format, malformed encoded forms |
| `internal/shared/pagination` | `pagination_test.go` | Limit/offset clamping, nil-item pages serialize as `[]` |
| `internal/shared/id` | `id_test.go` | UUIDv4 format/version/variant bits, 1000-id uniqueness, `IsValid` rejections |
| `internal/shared/validate` | `validate_test.go` | StableKey, RequiredString, OneOf, MaxDepth |
| `internal/domain/workflow` | `guards_test.go` | Every declarative guard type incl. failure reasons; unknown guard rejection |
| `internal/application/workflow` | `validate_test.go` | Workflow document validation (duplicates, initial states, endpoints, guards, self transitions) + transition guard evaluation |
| `internal/application/hierarchy` | `validate_test.go` | Hierarchy schema validation (duplicate keys, unknown/self references, cycles, board+container conflict) |
| `internal/application/hierarchy` | `path_test.go` | Materialized path construction/rewriting, reparenting cycle prevention, ancestor ordering — via the exported Service API with an in-memory repo |
| `internal/application/configuration` | `merge_test.go` | Draft/publish lifecycle, CAS conflicts, inheritance merge semantics, effective resolution, cycle rejection, version diff, export/import roundtrip |
| `internal/application/policy` | `service_test.go` | RBAC grants, node-subtree scoping, deny-rule precedence, ABAC allow rules, explainable decisions |
| `internal/application/task` | `validate_test.go` | Attribute-schema validation through the exported `Service.Create` flow with fakes (unknown keys, missing required, wrong types, invalid select options) |
| `internal/application/automation` | `conditions_test.go` | Condition matching (field ops, and/or/not, tag/assignee/state), loop protection, rate limiting, run records, trigger mapping |
| `tests/integration` | `mcp_protocol_test.go`, `mcp_stdio_test.go` | MCP JSON-RPC protocol contract and stdio end-to-end |

Unexported helpers (e.g. `validateAttributes`, `splitPath`,
`orderAlongPath`, `mergeJSON`, `conditionsMatch`) are intentionally covered
through their exported entry points, never by editing production code.
