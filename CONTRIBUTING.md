# Contributing to KanbanOS

Thanks for considering a contribution. KanbanOS is a Go modular monolith with
PostgreSQL as its system of record and REST, WebSocket and MCP transports.
This guide covers the development loop, the conventions the codebase
enforces, and what "done" means for a change.

Before your first change, read:

- [README.md](README.md) -- what the platform is and how to run it.
- [AGENTS.md](AGENTS.md) -- the codebase map and the rules reviewers enforce.
- [docs/COVERAGE.md](docs/COVERAGE.md) -- what is implemented, partial or
  scaffolded. It is the delivery honesty contract: do not claim more than it
  does.

Participation is governed by [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).
Security issues follow [SECURITY.md](SECURITY.md) and are never reported in a
public issue.

## Development environment

| Tool | Version | Notes |
|------|---------|-------|
| Go | 1.25 or newer | `go.mod` declares `go 1.25.0` |
| PostgreSQL | 16 | `docker-compose.yml` uses `postgres:16-alpine` |
| Docker + Compose | current | Optional, but the easiest way to get Postgres |
| Node | 20 | Only for the React app under `web/` |
| golangci-lint | optional | `make lint` is a no-op without it |
| GNU Make | any | Targets in the [Makefile](Makefile) |

The Makefile prepends `/home/z/tools/go/bin` to `PATH`; that path simply does
not exist on most machines and is harmless. Pass `GO=/path/to/go` if your
toolchain lives somewhere unusual.

### Local quick start

```bash
# 1. Postgres (or use any local PostgreSQL 16)
docker compose up -d postgres

# 2. Build the four binaries into ./bin
make build

# 3. Apply schema + demo data (migrations/000002 is the demo seed)
./bin/kanbanos-migrate \
  -database "postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable" up

# 4. Run the API (AUTH_SECRET is mandatory -- the server exits without it)
AUTH_SECRET=dev-secret-change-me ./bin/kanbanos-server

# 5. In another shell: the background worker (outbox, automations, due dates)
./bin/kanbanos-worker

# 6. Verify
curl -s http://localhost:8080/api/v1/health
curl -s -X POST http://localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"tenant_slug":"acme","username":"alice","password":"password123"}'
```

`AUTH_SECRET` is required by the API server and by MCP stdio. The worker only
reads `DATABASE_URL`. The binaries read the process environment directly;
compose additionally reads a `.env` file for `${AUTH_SECRET}`. Copy
[.env.example](.env.example) if that fits your tooling.

The demo credentials (`password123`, seeded agent tokens) are for development
only. Do not reuse them anywhere reachable.

## Build, test and lint commands

From the [Makefile](Makefile):

| Target | What it does |
|--------|--------------|
| `make help` | Lists the main targets. |
| `make build` | Builds `./bin/kanbanos-{server,worker,migrate,mcp-stdio}`. |
| `make run` / `make worker` | `go run ./cmd/server` / `./cmd/worker`. |
| `make migrate` | Applies pending migrations using `DATABASE_URL`. |
| `make migrate-down` | Reverts the most recent migration. |
| `make seed` | Intended to re-apply the demo seed (see the caveat below). |
| `make test` | `go test ./...`. |
| `make test-race` | `go test -race ./...`. |
| `make vet` | `go vet ./...`. |
| `make lint` | `golangci-lint run` (config: [.golangci.yml](.golangci.yml)). |
| `make tidy` | `go mod tidy`. |
| `make mcp-stdio` | Runs the stdio MCP server with the Makefile defaults. |
| `make docker-up` / `make docker-down` | Compose up (detached) / down with volumes. |
| `make web-install` / `web-dev` / `web-build` | npm install / Vite dev server / production build in `web/`. |

`gofmt -l .` must print nothing. Both `gofmt` and `go vet` are review gates as
well as CI gates.

### Tests

- `go test ./...` runs unit and application-layer tests plus the MCP protocol
  test; it needs no database.
- The stdio end-to-end test is opt-in and needs a migrated, seeded Postgres at
  the address hardcoded in the test (`127.0.0.1:5432`, `kanbanos/kanbanos`,
  database `kanbanos`):

  ```bash
  KANBANOS_INTEGRATION=1 go test ./tests/integration/... -v
  ```

- Test strategy, coverage and the planned PRD scenarios A-H are documented in
  [docs/development/testing.md](docs/development/testing.md) and
  [tests/README.md](tests/README.md).

New behavior needs a test at the lowest layer that can express it. Tests may
not hardcode workflow state keys or node types outside seed/fixture
configuration.

## Screenshots for UI changes

Any change under `web/` (or to a user-visible API-driven surface) must carry
visual evidence. The PR template has a **Screenshots** section: attach images
there, with a before/after pair when fixing a bug. A UI change with no visual
delta still needs a short note explaining why.

How to capture and attach:

1. Run the web app (`make web-install && make web-dev`) against a backend and
   capture the changed screen (a full-window screenshot is fine; zoom in on
   the changed component when it is small).
2. Attach it to the task in KanbanOS (task drawer -> Screenshots &
   attachments -> paste, drop or choose the image) or upload it directly:

   ```bash
   curl -s -X POST http://localhost:8080/api/v1/tasks/<task-id>/attachments \
     -H "Authorization: Bearer $TOKEN" \
     -F "file=@web/docs/screenshots/attachment-uploader.png"
   ```

3. Reference committed evidence from the PR body when the image belongs in
   the repo, e.g.
   `![attachment uploader](web/docs/screenshots/attachment-uploader.png)`.

Accepted formats are PNG, JPEG, WebP and GIF up to 10 MiB. The API validates
magic bytes, not the declared MIME type. See
[docs/api/attachments.md](docs/api/attachments.md) for the full contract.

## Code layout

| Path | Contents |
|------|----------|
| `cmd/server` | Composition root for REST, WebSocket and MCP HTTP. |
| `cmd/worker` | Outbox consumer (automations, notifications) and due-date scan. |
| `cmd/migrate` | SQL migration runner. |
| `cmd/mcp-stdio` | MCP over stdin/stdout for local clients. |
| `internal/domain/<engine>` | Plain models, constants and pure functions. |
| `internal/application/<engine>` | Services, business rules, repository interfaces. |
| `internal/infrastructure/postgres` | pgx repositories, `Store`, ambient transactions, outbox. |
| `internal/transport/{http,websocket,mcp}` | Thin adapters over the services. |
| `internal/shared` | Errors, JWT (`authx`), PBKDF2 (`hash`), context, ids, clock, pagination, validation. |
| `migrations` | `000001_init` (schema) and `000002_seed_demo` (demo tenants). |
| `scripts` | `mktoken` (development JWTs), `genhash` (PBKDF2 hashes), `smoke_test.sh`. |
| `tests` | Cross-cutting integration tests. |
| `web` | React + TypeScript frontend. |
| `docs` | Architecture, API, MCP, development and deployment documentation. |

The layer rules are strict: dependencies point inward; transport never owns
business logic; repositories are the only place with SQL.

## Adding a domain or engine

Follow the existing engine packages (this is the [AGENTS.md](AGENTS.md)
recipe):

1. **Domain** -- `internal/domain/<engine>/models.go`: structs with JSON tags,
   constants, pure functions. Import nothing from application or
   infrastructure.
2. **Application service** -- `internal/application/<engine>/service.go`:
   declare the consumer-side `Repository` interface, implement the rules,
   return `*apperrors.AppError` from `internal/shared/errors`.
3. **Repository interface** -- lives in the application package; the Postgres
   implementation satisfies it.
4. **Postgres repository** -- `internal/infrastructure/postgres/<engine>_repo.go`.
   Accept `ctx`, read the ambient transaction through the store helper, and
   filter every query by `tenant_id`.
5. **Transport** -- `internal/transport/http/handlers_*.go` plus a route in
   `server.go`. Decode, call one service method, respond through the envelope
   helpers. Authorization happens inside the service, never in the handler.
6. **Wire it** -- construct the repo and service in `cmd/server/main.go` (and
   `cmd/mcp-stdio/main.go` if MCP should expose it). MCP tools go in
   `internal/transport/mcp/tools.go` under the matching capability group.
7. **Migration** -- add `migrations/000NNN_<name>.up.sql` and `.down.sql`.

Read [docs/architecture/backend.md](docs/architecture/backend.md) for context
propagation, the error model and the ambient-transaction pattern.

## Migration workflow

```bash
make migrate         # apply pending migrations
make migrate-down    # revert the most recent one
make seed            # see the caveat below
```

The runner is `cmd/migrate`, not a third-party tool. It reads `-database`
(`DATABASE_URL`), `-migrations` (`MIGRATIONS_DIR`, default `./migrations`) and
`-dir up|down`, applies files in lexical order, and records versions in
`schema_migrations`.

Rules:

- Never edit `000001_init` or `000002_seed_demo`; they are the applied,
  verified baseline. Add a new numbered pair instead.
- The demo data is migration `000002`, so on a fresh database a plain `up`
  loads both the schema and the demo tenants.
- **Current caveat:** the Makefile, README and compose file pass `-seed up`,
  but the current runner defines no `-seed` flag; it exits with
  `flag provided but not defined: -seed`. Use `up` (which already includes
  `000002`), or re-run `migrations/000002_seed_demo.up.sql` directly if you
  only need the demo data re-applied. The seed is idempotent.
- For production, keep the demo seed out of the database. Since `up` applies
  every file in the directory, use a migrations directory that excludes
  `000002`, or initialize with `000001_init.up.sql` and record version 1 in
  `schema_migrations` yourself. See
  [docs/operations/runbook.md](docs/operations/runbook.md).
- Take a backup before migrating anything you care about:
  [docs/deployment/backup-and-recovery.md](docs/deployment/backup-and-recovery.md).

## Contributing an MCP tool

MCP tools are thin adapters, exactly like REST handlers:

1. Add the tool in `internal/transport/mcp/tools.go`, in the capability group
   it belongs to (A identity, C hierarchy, E boards, F workflows, G tasks,
   I agents, K search/catalogue).
2. Parse arguments into a typed struct, call **one** existing application
   service method, and return the result. Guard evaluation, concurrency and
   authorization stay in the service.
3. Never accept caller identity (`agent_id`, `tenant_id`, `user_id` as "who am
   I") as a tool argument. Target ids such as `delegate_agent_id` are fine;
   they are validated by authorization.
4. Use the shared schema helpers (`strProp`, `numProp`, `strSliceProp`,
   `schema`) for the input schema.
5. Update [docs/mcp/tools.md](docs/mcp/tools.md) and, if you add a resource or
   prompt, its page.
6. Add a protocol-level test (see `tests/integration/mcp_protocol_test.go`) or
   extend the stdio end-to-end test when the tool touches the real database.

Every `tools/call` in the API server process is recorded in
`mcp_tool_invocations` by the audit recorder; do not log secrets or full
credentials yourself.

## Commit and pull request conventions

- One logical change per pull request. Keep refactors out of feature PRs.
- Write imperative commit subjects, e.g.
  `task: reject stale transitions with current version detail`.
- Explain **why** in the body; the diff already shows what changed.
- Reference the issue a PR closes.
- Include the migration, code, tests and documentation for a change in the
  same PR.
- Do not commit binaries (`bin/` is ignored), `.env` files, secrets or
  `node_modules/`.
- Run `gofmt -l .`, `go vet ./...` and `go test ./...` before pushing.

The pull request template repeats the checklist. Maintainers may ask for
changes; review is best-effort, as described in [SUPPORT.md](SUPPORT.md).

## Definition of done

A change is done when:

- [ ] `gofmt -l .` is empty and `go vet ./...` passes.
- [ ] `go test ./...` passes; concurrency-sensitive code also passes
      `go test -race ./...`.
- [ ] A schema change has a new `migrations/000NNN_*.up.sql` + `.down.sql`
      pair; `000001`/`000002` are untouched.
- [ ] Every new repository query filters by `tenant_id`.
- [ ] Authorization goes through the policy service (`require(ctx, action,
      resource)`), with an explainable reason on denial.
- [ ] Errors use `internal/shared/errors`; no new error shapes.
- [ ] Events are published through the outbox **inside** the same
      transaction as the state change.
- [ ] No product semantics are hardcoded (state keys, node types, task types,
      capability names) outside seed/fixture data.
- [ ] No business logic was copied into a handler or MCP tool.
- [ ] Configuration documents are interpreted, never executed.
- [ ] Documentation is updated when behavior changes:
      [docs/COVERAGE.md](docs/COVERAGE.md) for status,
      [docs/api/rest-api.md](docs/api/rest-api.md) for endpoints,
      [docs/mcp/tools.md](docs/mcp/tools.md) for tools, and
      [CHANGELOG.md](CHANGELOG.md) for user-visible changes.
- [ ] Frontend changes typecheck and build (`make web-build`), and any UI
      claim matches what is actually wired.

## Where to get help

Read [SUPPORT.md](SUPPORT.md) for the documentation map and where to ask
questions. For a bug or a proposal, use the GitHub issue templates.
