# Development Setup

## Prerequisites

| Tool | Version | Notes |
|------|---------|-------|
| Go | >= 1.25 | `go.mod` declares `go 1.25.0`; the Dockerfile uses `golang:1.23-alpine`, which auto-downloads the newer toolchain (GOTOOLCHAIN=auto). Install a matching toolchain locally. |
| PostgreSQL | 16 | Compose uses `postgres:16-alpine`; local installs work too. |
| Node | 20 | Web UI development and the compose `web` image (`web/Dockerfile`). |
| Docker + Compose | current | For the containerized quickstart. |
| golangci-lint | optional | `make lint` is a no-op without it. |

## Repository variables and environment

Copy `.env.example` to `.env` if your tooling loads it (the Go binaries read
the process environment directly; compose reads `.env` for `${AUTH_SECRET}`).

| Variable | Default (code) | Used by | Meaning |
|----------|----------------|---------|---------|
| `HTTP_ADDR` | `:8080` | server | REST + WebSocket listen address |
| `DATABASE_URL` | `postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable` | all | Postgres DSN |
| `HTTP_*_TIMEOUT`, `DB_MAX_CONNS`, `DB_ACQUIRE_TIMEOUT` | see [configuration](../deployment/configuration.md) | server, worker | HTTP timeouts and database pool limits |
| `AUTH_SECRET` | -- (required) | server, worker, mcp-stdio | HS256 JWT signing secret; server exits without it |
| `MCP_HTTP_ENABLED` | `false` | server | start the MCP Streamable HTTP listener |
| `MCP_HTTP_ADDR` | `:8081` | server | MCP HTTP listen address |
| `MCP_RATE_LIMIT_ENABLED` | `true` | server, mcp-stdio | token-bucket limiter for MCP tool calls |
| `MCP_RATE_LIMIT_RPS` | `50` | server, mcp-stdio | tokens per second per identity/session |
| `MCP_RATE_LIMIT_BURST` | `100` | server, mcp-stdio | bucket burst size |
| `REDIS_URL` | empty | reserved | not consumed by current code |
| `WORKER_ENABLED` | `true` | reserved | worker behavior is a separate binary today |
| `WORKER_POLL_INTERVAL` | `2s` | worker | webhook check and fallback outbox poll |
| `STORAGE_DRIVER` | `local` | server, worker | attachment blob driver: `local` or `s3` |
| `STORAGE_LOCAL_DIR` | `./data/attachments` | server, worker | content-addressed attachment root (local driver) |
| `S3_ENDPOINT` / `S3_BUCKET` / `S3_REGION` / `S3_ACCESS_KEY` / `S3_SECRET_KEY` | empty / empty / `us-east-1` / empty / empty | server, worker | S3-compatible storage (required when `STORAGE_DRIVER=s3`) |
| `STORAGE_TENANT_QUOTA_BYTES` | `0` (unlimited) | server | per-tenant logical attachment quota; over-limit uploads get `413 quota_exceeded` |
| `STORAGE_MAX_ATTACHMENTS_PER_TASK` | `50` | server | per-task attachment cap (`0` disables) |
| `STORAGE_GC_ENABLED` / `STORAGE_GC_INTERVAL` / `STORAGE_GC_GRACE` | `true` / `6h` / `1h` | worker | orphaned-blob garbage collection and its safety window |
| `LOG_LEVEL` | `info` | server | debug / info / warn / error |
| `LOG_FORMAT` | `json` | reserved | slog JSON is hardcoded today |
| `METRICS_ADDR` | `:9090` | server, worker | Prometheus `/metrics` listen address (`off` disables) |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | empty | server, worker, mcp-stdio | OTLP/HTTP collector base URL; empty disables tracing |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | empty | server, worker, mcp-stdio | traces-specific OTLP override |
| `OTEL_SERVICE_NAME` | per binary | server, worker, mcp-stdio | resource `service.name` override |
| `OTEL_SERVICE_VERSION` | `1.0.0` | server, worker, mcp-stdio | resource `service.version` |
| `OTEL_SDK_DISABLED` | unset | server, worker, mcp-stdio | `true` forces the no-op tracer |
| `DEFAULT_PAGE_SIZE` | `50` | reserved | pagination default |
| `MAX_PAGE_SIZE` | `200` | reserved | pagination cap |

Honest note: `REDIS_URL`, `LOG_FORMAT` and the pagination vars are declared
in `.env.example` as forward-looking configuration; the current code consumes
the server/worker/MCP subset listed above. Metrics and tracing are documented
in [operations/observability.md](../operations/observability.md).
See [docs/COVERAGE.md](../COVERAGE.md) sections 30/33.

## Make targets

```
make help        # target list
make build       # ./bin/kanbanos-{server,worker,migrate,mcp-stdio}
make run         # go run ./cmd/server
make worker      # go run ./cmd/worker
make migrate     # go run ./cmd/migrate -database "$DATABASE_URL" up
make migrate-down
make seed        # demo seed; currently passes -seed, which cmd/migrate does not define -- plain `make migrate` applies 000002 too
make mcp-stdio   # go run ./cmd/mcp-stdio with Makefile defaults
make test        # go test ./...
make test-race   # go test -race ./...
make vet         # go vet ./...
make lint        # golangci-lint run
make tidy        # go mod tidy
make docker-up   # docker compose up --build -d
make docker-down # docker compose down -v
make web-install / web-dev / web-build   # cd web && npm install / dev / build
```

`DATABASE_URL` defaults to
`postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable` and
`AUTH_SECRET` to `dev-secret-change-me` inside the Makefile.

## Step-by-step (local, no Docker for the app)

```bash
# 1. Postgres (any method); compose is convenient:
docker compose up -d postgres

# 2. Build binaries
make build

# 3. Apply schema + demo seed (plain `up` applies 000002_seed_demo too)
./bin/kanbanos-migrate -database "$DATABASE_URL" up

# 4. Run the API
AUTH_SECRET=dev-secret-change-me ./bin/kanbanos-server
# (optional) MCP over HTTP:
MCP_HTTP_ENABLED=true AUTH_SECRET=dev-secret-change-me ./bin/kanbanos-server

# 5. Run the background worker
AUTH_SECRET=dev-secret-change-me ./bin/kanbanos-worker

# 6. Verify
curl -s http://localhost:8080/api/v1/health
curl -s -X POST http://localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"tenant_slug":"acme","username":"alice","password":"password123"}'
```

## Web dev server

The React + TypeScript SPA lives in `web/` (Vite, Node 22.22.2 or later):

```bash
make web-install    # npm install
make web-dev        # Vite on :5173, proxying /api (and WebSocket) to :8080
make web-build      # tsc + vite build (part of the CI Web build gate)
cd web && npm run lint && npm test   # the rest of that gate
```

Run the API server first; the Vite proxy in `web/vite.config.ts` forwards
`/api` to `http://localhost:8080`. The compose `web` service instead builds
`web/Dockerfile` and serves the SPA from nginx, proxying `/api/` and
`/api/v1/ws` to the server. Status: [docs/COVERAGE.md](../COVERAGE.md)
sections 21/28; manual UI checklists in `web/docs/`.

## Seed data inventory

Migration `000002_seed_demo` (idempotent, applied by plain `make migrate` /
compose `migrate` `up`):

- **Tenant `acme`** -- workspace `engineering`; hierarchy schema
  `engineering_org` (Federation > Organization > Department > Team > Project
  > Board) with materialized nodes; users alice (tenant_admin), bob
  (member), carol (viewer), password `password123`; agents atlas
  (backend-development/code-review/testing) and scout
  (research/data-analysis/documentation) with `agent_token` credentials;
  six system roles; workflow `software_dev`
  (backlog > ready > implementation > review > testing > completed, with the
  `pr_url` guard on submit_review and a blocked detour); task types
  task/bug/feature/agent_execution; board `eng-kanban` with columns
  projecting workflow states (WIP limits on In Progress/Review).
- **Tenant `helix`** -- workspace; schema `research_org` (Program >
  Laboratory > Experiment > Dataset > Analysis > Workboard); user dana
  (`password123`); agent helix-agent; workflow `research_pipeline`; task
  types experiment_run/dataset_prep/analysis_task; a workboard.
- Six agent capabilities catalogue for acme.

No cards are seeded. Migration `000018_remove_placeholder_tasks` deletes the
demo placeholder tasks from both tenants (with their workflow instances,
history and comments), so each workspace starts with an empty board and
per-workspace numbering at 1. The tenants, boards, workflows, identities and
configuration from `000002_seed_demo` remain.

Re-running the seed is safe (`ON CONFLICT DO NOTHING`); `make migrate-down`
steps the schema back.

## IDE and tooling notes

- Route table lives in `internal/transport/http/server.go` -- the fastest
  way to learn the API surface.
- `go vet ./...` and `gofmt` must stay clean ([AGENTS.md](../../AGENTS.md)).
- For MCP experiments, see [docs/mcp/setup.md](../mcp/setup.md).
