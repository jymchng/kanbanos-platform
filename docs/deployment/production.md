# Production Deployment

Guidance for running KanbanOS beyond a single compose host. The binaries are
cloud-native in the plain sense: stateless processes + one PostgreSQL.

## Topology

```
            Internet
               |
        TLS termination (reverse proxy)
        / -> web SPA (static)   /api/v1 -> server fleet   /mcp -> server fleet (MCP_HTTP_ADDR)
               |
   +-----------+------------+
   |                        |
 server xN (REST/WS/MCP)   worker xN (outbox + scans)
   |                        |
   +-----------+------------+
               |
        PostgreSQL (primary + replica(s), PITR-capable backups)
```

## Reverse proxy guidance

- Terminate TLS; forward to `HTTP_ADDR` (`:8080`). Suggested timeouts:
  read/write generous enough for WebSocket (hours) -- disable proxy read
  timeout on the WS route or use a dedicated listener. The server has its own
  timeouts and exempts its long-lived routes, see
  [configuration](configuration.md#requests-that-outlive-the-http-timeouts).
- **WebSocket**: `/api/v1/ws` needs `Upgrade`/`Connection` header
  forwarding (e.g. nginx `proxy_set_header Upgrade $http_upgrade; ...`
  plus `proxy_http_version 1.1`).
- **MCP HTTP**: if `MCP_HTTP_ENABLED=true`, route `/mcp` (on
  `MCP_HTTP_ADDR`, default `:8081`) with the same TLS. Only expose it where
  agents can reach it; bearer JWT is the sole gate.
- Pass `X-Request-ID` through if your edge assigns one; the audit model has
  a `correlation_id` field for joinery.
- Do not cache `/api/v1/*`; responses are tenant-scoped and bearer-authed.
- **Web SPA**: `web/` builds to static assets (`npm run build`). Serve them
  from a static host or the shipped nginx image, with SPA fallback to
  `index.html` and `/api` + `/api/v1/ws` proxied to the server fleet
  ([web/nginx.conf](../../web/nginx.conf)). With a host or proxy of your own:
  - Add `X-KanbanOS-Web-Build` to the answers under `/api/`, with the id that
    the build wrote into `<meta name="kanbanos-build">` in `dist/index.html`.
    Open tabs compare it with their own and offer a reload. The shipped image
    does this by itself. Without the header nothing breaks: tabs then notice an
    update only when a file is missing.
  - Send `Cache-Control: no-cache` with `index.html`, and answer 404 for a
    missing file under `/assets/`, not `index.html`.
  - With several web replicas, a new tab can offer a reload while old ones still
    answer. It stops when all are updated.

## Horizontal scaling

- **API servers**: fully stateless; scale N replicas behind the proxy. The
  only shared state is PostgreSQL and (for WebSocket fan-out) the fact that
  events are persisted to the outbox -- a client connected to server A sees
  events published by server B because the hub reads from the database
  (subscriptions + replay), and same-process publishes are pushed directly.
- **Workers**: run any number concurrently. Each event is claimed with
  `SELECT ... FOR UPDATE SKIP LOCKED` and handled in one transaction, so events
  are distributed and what they write exists once, also when a worker is stopped
  or killed. Sending webhooks and email stays at-least-once. Due-date scans run
  per worker, but each reminder has a fixed id and is stored once, and each
  due-date rule records one run per card and due date before it acts. Due dates
  that passed more than 24 hours ago are left alone, so what fell due during a
  longer worker outage is not caught up.
  An event that fails three times to be handled as a whole (its database
  connection is lost, or a deadlock) is set aside for 30 poll intervals and then
  tried again; later events of the same card wait for it, others go ahead. Look
  for `"handling an event failed"` in the log and a backlog metric that does not
  return to 0. **Upgrading from a version before card #272:** stop the old
  workers before starting new ones. An old worker that is still running can
  repeat its own batch when it stops, and does not keep a card's events in
  order with the new ones.
- **Migrations**: run once per release by a job/pipeline step
  (`kanbanos-migrate`), never concurrently; the `schema_migrations` bookkeeping
  makes reruns safe.
- **MCP stdio**: per-client process; scales out wherever clients live (it
  connects directly to PostgreSQL, so network-reachability and a read/write
  account are prerequisites).

## Backups

PostgreSQL is the only state. Requirements:

- Nightly base backups (`pg_dump` custom format) + WAL archiving for
  point-in-time recovery (see [backup-and-recovery.md](backup-and-recovery.md)).
- Test restores regularly; the restore drill is documented in the same file.

## Secrets management

- `AUTH_SECRET` is the crown jewel: everyone holding it can mint valid
  JWTs. Inject from a secret manager (Vault, AWS Secrets Manager, k8s
  secrets) as an env var; never bake it into images or compose files.
  Rotating it invalidates all outstanding tokens (they fail signature
  verification) -- schedule rotation with that blast radius in mind.
- `DATABASE_URL` credentials: least-privilege role for app servers/workers;
  a separate role for migrations (DDL); read-only role for analytics if
  needed.
- Demo seed credentials (`password123`, agent token prefixes) are for
  development only -- do not apply `000002_seed_demo` to production; run
  migrations from a directory without it (`-migrations`, or initialize from
  `000001_init` and record version 1).

## Observability

Current reality (honest):

- **Logging**: structured JSON via `log/slog` on stdout (`LOG_LEVEL`
  controls verbosity). Standard log collection (Promtail/Fluent Bit -> Loki
  etc.) works out of the box. Key lines: `http listening`,
  `mcp http listening`, `metrics listening`, `worker started`, error lines
  for automation/notification/consume failures.
- **Audit trail**: `audit_events` + `mcp_tool_invocations` +
  `mcp_resource_access` are queryable operational history (`GET /activity`).
- **Metrics**: Prometheus text exposition on `METRICS_ADDR` (default
  `:9090`) from both the server and the worker: HTTP request counts and
  latency, MCP tool calls and rate-limit decisions, outbox
  throughput/latency/backlog, due-date scans, pgx pool counters and Go
  runtime gauges. Each process exposes its own registry; scrape both. See
  [operations/observability.md](../operations/observability.md) for the
  catalogue and a scrape config.
- **Tracing**: OTLP/HTTP JSON export when
  `OTEL_EXPORTER_OTLP_ENDPOINT` is set, with `service.name`/`service.version`
  resource attributes, W3C `traceparent` propagation, and spans on HTTP
  requests, MCP tool calls and outbox consumption. Unset means a no-op
  tracer. See
  [operations/observability.md](../operations/observability.md).

## Release procedure

1. CI: `gofmt`, `go vet`, `go test` and the web build
   (see [testing](../development/testing.md)).
2. Build and push images (multi-stage Dockerfile, static binaries).
3. When the changelog has an upgrade note for it, run
   `kanbanos-access-report -database "$DSN"` and settle the access it lists.
4. Run migrations as a separate step: `kanbanos-migrate -database "$DSN"`.
5. Rolling-restart servers, then workers (both tolerate old/new mix; the
   outbox decouples them).
6. Post-checks: `GET /api/v1/health`, login probe, outbox-lag query, one
   MCP `initialize` round-trip.
