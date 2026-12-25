# Code Generation

Current stance: **no code generation is used or required**. The codebase is
hand-written Go with a minimal dependency tree, structured so that
generation can be introduced surgically if/when the team wants it.

## Current minimal-dependency approach

`go.mod` requires exactly two direct dependencies:

- `github.com/jackc/pgx/v5` -- PostgreSQL driver/pool.
- `github.com/gorilla/websocket` -- WebSocket hub.

Everything else is standard library: `net/http` (Go 1.22+ method+path
patterns), `encoding/json`, `log/slog`, `crypto/*` for HS256 JWTs and
PBKDF2. Consequences:

- Builds are hermetic and fast; supply-chain surface is tiny.
- The repository interfaces and SQL stay visible and reviewable -- there is
  no hidden mapper layer.
- JWT/pbkdf2 implementations are small, audited, and covered by the
  contracts in `internal/shared/authx` / `internal/shared/hash`.

## Where sqlc slots in

The repository layer is written sqlc-ready:

- Every query is a named Go function with explicit column lists and
  positional parameters (`$1, $2, ...`) -- e.g. `TaskRepo.ClaimAtomic` is a
  single conditional UPDATE statement.
- Scan targets are the plain domain structs with json.RawMessage fields,
  matching sqlc's generated style.
- Introducing sqlc later means: add `sqlc.yaml`, move the SQL strings from
  `internal/infrastructure/postgres/*_repo.go` into `queries/*.sql`, and
  replace hand-written scan code with generated code package-by-package.
  No domain or application code changes.

Recommended order if adopted: hierarchy repo (most SQL surface), task repo
(most performance-sensitive), then the rest.

## Where OpenAPI generation slots in

- The complete route table lives in one file
  (`internal/transport/http/server.go`) with typed handlers and a single
  envelope/error mapping (`respond.go`, `helpers.go`) -- the OpenAPI 3.0
  contract at `api/openapi/openapi.yaml` mirrors it and can be regenerated
  from it.
- `api/openapi/routes_test.go` compares that route table with the spec in the
  normal Go test job. Every REST route is documented, and a new route must be
  too.
- `api/openapi/schema_fields_test.go` compares schemas with the JSON tags of the
  Go structs behind them. Add a line there when you add a schema.
- `api/openapi/` is the home for the spec and, if desired, generated
  client/server stubs.
- Response shapes are stable and documented in
  [docs/api/rest-api.md](../api/rest-api.md); the enveloped
  `{"data","meta"}` pattern and the error-code list make a schema mechanical.

## MCP typing

Tool input schemas are constructed with small helpers (`strProp`,
`numProp`, `strSliceProp`, `schema`) in `internal/transport/mcp/tools.go`.
If the catalogue grows, a generation step could derive `tools/list` JSON
Schemas from Go structs; today the helpers keep the 62 tools readable in one
file.

## Reproducibility notes

- `go.mod`/`go.sum` pin everything; `make tidy` keeps them minimal.
- Docker builds use `CGO_ENABLED=0` static binaries with `-ldflags="-s -w"`
  ([Dockerfile](../../Dockerfile)), so images are reproducible given the
  same source tree.
- Migrations are plain SQL files applied in lexical order by `cmd/migrate`
  with checksum-tracked bookkeeping -- no migration tool magic.
- Seed data is idempotent SQL (`ON CONFLICT DO NOTHING`), so environments
  rebuild to identical demo state.
- Go version: `go.mod` declares `go 1.25.0`; pin toolchains accordingly (the
  Dockerfile's golang:1.23 image auto-fetches the newer toolchain via
  GOTOOLCHAIN=auto).

## Deliberate non-goals

- No ORM (struct/SQL mirroring is the discipline instead).
- No DI/codegen framework; composition is explicit in `cmd/*` roots.
- No schema-at-runtime generation from JSONB documents: configuration
  documents are data, and engines interpret them with compiled validators.
