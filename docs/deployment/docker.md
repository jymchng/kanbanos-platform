# Deployment: Docker

## Image build

The root [Dockerfile](../../Dockerfile) is a two-stage build:
1. **Build stage** (`golang:1.23-alpine`): `go mod download`, then compiles
   all four binaries statically (`CGO_ENABLED=0`, `-ldflags "-s -w"`):
   `kanbanos-server`, `kanbanos-worker`, `kanbanos-mcp-stdio`,
   `kanbanos-migrate`.
2. **Runtime stage** (`alpine:3.20`): adds `ca-certificates` + `tzdata`,
   copies binaries and `migrations/`, runs as **uid 65534 (nobody)**,
   `ENTRYPOINT ["/app/kanbanos-server"]` (services override the entrypoint).

The web image ([web/Dockerfile](../../web/Dockerfile)) is separate: a
`node:22-alpine` stage runs `npm install && npm run build`, then `nginx:alpine`
serves `dist/` with [web/nginx.conf](../../web/nginx.conf) (SPA fallback, and
proxying `/api/` plus the upgraded `/api/v1/ws` to `server:8080`). The build
stage writes the id of the web build into `nginx.conf`, which repeats it on every
API answer.

## Compose services

[docker-compose.yml](../../docker-compose.yml) defines:

| Service | Image | Purpose | Ports | Health/dependency |
|---------|-------|---------|-------|-------------------|
| `postgres` | `postgres:16-alpine` | database (`kanbanos`/`kanbanos`/`kanbanos`) | 5432 | `pg_isready` healthcheck (5s interval, 10 retries) |
| `migrate` | built | runs `kanbanos-migrate -database ... -seed up` (the runner has no `-seed` today; override with `up`) | -- | waits for postgres healthy; server/worker wait for its success |
| `server` | built | REST + WebSocket (`:8080`) | 8080 | depends on migrate completing successfully |
| `worker` | built | outbox consumption + due-date scans | -- | depends on migrate |
| `web` | `./web` | React SPA served by nginx | 3000->80 | depends on server; proxies `/api/` and `/api/v1/ws` to it |

Environment in compose:

- server: `HTTP_ADDR=:8080`, `DATABASE_URL` (postgres service), `AUTH_SECRET`
  (from host env, default `dev-secret-change-me`), `LOG_LEVEL=info`.
- worker: `DATABASE_URL`, `AUTH_SECRET`.
- migrate: DSN as command arguments.

**MCP HTTP is not enabled in compose** (no `MCP_HTTP_ENABLED`); use stdio
against the compose Postgres, or add
`MCP_HTTP_ENABLED: "true"` / `MCP_HTTP_ADDR: ":8081"` to the server service
and expose the port.

## Running

```bash
# 1. Postgres
docker compose up -d postgres

# 2. Migrations + demo seed. The compose migrate service passes -seed, which
#    cmd/migrate does not define, so override the command with plain `up`:
docker compose run --rm migrate \
  -database "postgres://kanbanos:kanbanos@postgres:5432/kanbanos?sslmode=disable" up

# 3. API, worker and web UI (http://localhost:3000)
docker compose up -d --no-deps server worker web

docker compose down -v      # make docker-down (destroys the volume too)
```

`make docker-up` builds every service including `web`, but the compose
`migrate` command still passes `-seed`; use the steps above until that is
fixed.

First login check:

```bash
curl -s -X POST http://localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"tenant_slug":"acme","username":"alice","password":"password123"}'
```

## Environment configuration

Set `AUTH_SECRET` on the host (or an env file) so server/worker share the
signing secret:

```bash
export AUTH_SECRET=$(openssl rand -hex 32)
docker compose up -d postgres
docker compose up -d --no-deps server worker web
```

Full reference: [configuration.md](configuration.md).

## Health checks

- Postgres: `pg_isready -U kanbanos` (compose healthcheck).
- Migrate: exit code 0 marks the one-shot service complete; dependents gate
  on `service_completed_successfully`.
- Server: `GET /api/v1/health` is the application liveness probe (public,
  no auth). It is HTTP 200 also with the status `degraded`. Wire it into your orchestrator; the compose file does not add an
  HTTP healthcheck for the server yet.
- Worker: no HTTP endpoint; liveness = process alive + "worker started" log
  line (JSON on stdout). It ends with an error when the migrations have not run.

## Data persistence

`pgdata` named volume holds the database. `docker compose down` preserves
it; `down -v` deletes it. Backup strategy:
[backup-and-recovery.md](backup-and-recovery.md).

## MCP over stdio from the host

Point a client at the compose database directly:

```bash
KANBANOS_TOKEN="<jwt>" ./bin/kanbanos-mcp-stdio \
  -database "postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable" \
  -auth-secret "$AUTH_SECRET"
```

(the compose Postgres is published on host port 5432).
Setup details: [docs/mcp/setup.md](../mcp/setup.md).

## Production notes

Compose is a development/staging convenience. For production topology
(reverse proxy, multiple servers/workers, secrets, observability), see
[production.md](production.md).
