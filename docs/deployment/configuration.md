# Configuration Reference

Complete environment variable reference. Sources of truth:
`.env.example`, `cmd/server/main.go` (`loadConfig`), `cmd/worker/main.go`,
`cmd/mcp-stdio/main.go`, `Makefile`, `docker-compose.yml`.

## Consumed today

| Variable | Default | Consumers | Description |
|----------|---------|-----------|-------------|
| `HTTP_ADDR` | `:8080` | server | Listen address for REST + WebSocket. |
| `HTTP_READ_HEADER_TIMEOUT` | `10s` | server | Time a client has to send its request headers. |
| `HTTP_READ_TIMEOUT` | `2m` | server | Time a client has to send a whole request. |
| `HTTP_WRITE_TIMEOUT` | `2m` | server | Time from the request headers to the end of the response. |
| `HTTP_IDLE_TIMEOUT` | `2m` | server | How long a connection may stay open between requests. Keep it longer than the idle timeout of a proxy that reuses connections. |
| `HTTP_TRANSFER_TIMEOUT` | `15m` | server | Replaces the read and write timeouts for attachment uploads and downloads. |
| `DATABASE_URL` | `postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable` | server, worker, migrate (flag `-database`), mcp-stdio (flag `-database`) | PostgreSQL DSN. Compose builds the service DNS name variant. |
| `DB_MAX_CONNS` | `20` | server, worker | Database connections per process. The total over all processes must stay below PostgreSQL's `max_connections`; each process opens one more for notifications. |
| `DB_ACQUIRE_TIMEOUT` | `5s` server, `1m` worker | server, worker | How long to wait for a free connection when all are in use. It does not limit queries. |
| `AUTH_SECRET` | **required** (server exits if empty) | server, worker, mcp-stdio (flag `-auth-secret`) | HS256 signing secret for all platform JWTs. Must be identical across processes; changing it invalidates all tokens. |
| `MCP_HTTP_ENABLED` | `false` | server | When `"true"`, serves MCP Streamable HTTP on `MCP_HTTP_ADDR`. Not set in compose. |
| `MCP_HTTP_ADDR` | `:8081` | server | Listen address for the MCP HTTP endpoint (`POST /mcp`). |
| `MCP_RATE_LIMIT_ENABLED` | `true` | server, mcp-stdio | Token-bucket limiter around MCP `tools/call`, keyed per identity/session. Set `false` to disable. |
| `MCP_RATE_LIMIT_RPS` | `50` | server, mcp-stdio | Tokens refilled per second per identity/session. |
| `MCP_RATE_LIMIT_BURST` | `100` | server, mcp-stdio | Maximum burst size of the bucket. |
| `AGENT_MESSAGE_RATE_PER_MINUTE` | `120` | server, mcp-stdio | Agent messages one identity can send per minute, sustained. Shared by all processes through the database. |
| `AGENT_MESSAGE_BURST` | `60` | server, mcp-stdio | Agent messages one identity can send at once. |
| `AGENT_MAILBOX_LIMIT` | `1000` | server, mcp-stdio | Unacknowledged agent messages one identity can hold. |
| `LOG_LEVEL` | `info` | server | `debug`, `info`, `warn`, `error` (slog level). JSON logs on stdout. |
| `STORAGE_DRIVER` | `local` | server, worker | Attachment blob driver: `local` (filesystem) or `s3` (any S3-compatible object store). An unknown value fails startup with the supported names. |
| `STORAGE_LOCAL_DIR` | `./data/attachments` | server, worker | Root directory for content-addressed attachment files (`<aa>/<bb>/<sha256>`). Created on startup. Ignored by the S3 driver. |
| `S3_ENDPOINT` | empty | server, worker | S3-compatible endpoint URL, e.g. `http://minio:9000`. Required when `STORAGE_DRIVER=s3`. |
| `S3_BUCKET` | empty | server, worker | Bucket holding attachment objects. Required for the S3 driver. |
| `S3_REGION` | `us-east-1` | server, worker | SigV4 signing region. |
| `S3_ACCESS_KEY` / `S3_SECRET_KEY` | empty | server, worker | Credentials for the S3 driver. Required together. |
| `STORAGE_TENANT_QUOTA_BYTES` | `0` | server | Logical attachment bytes allowed per tenant (`0` disables the quota). Logical means one count per attachment row even when identical bytes are deduplicated on disk. Exceeding it returns HTTP `413` with code `quota_exceeded`. |
| `STORAGE_MAX_ATTACHMENTS_PER_TASK` | `50` | server | Attachment rows allowed per task (`0` disables the cap). |
| `STORAGE_GC_ENABLED` | `true` | worker | Enable garbage collection of blobs no attachment references (including blobs orphaned by cascade-deleted tasks). |
| `STORAGE_GC_INTERVAL` | `6h` | worker | How often the worker runs a collection pass. |
| `STORAGE_GC_GRACE` | `1h` | worker | Objects modified more recently than this are never collected, protecting uploads whose metadata transaction has not committed yet. |
| `METRICS_ADDR` | `:9090` | server, worker | Prometheus `/metrics` listen address. `off` disables it. Each process has its own registry; use distinct ports when both run on one host. |
| `PPROF_ADDR` | `off` | server | Listen address for the Go profiling endpoints (`/debug/pprof/`). `off` (or empty) disables the listener. It is a separate debug server, never the public API port, and every request needs a bearer token whose tenant-scoped role grants `configure` (tenant administrator). Prefer binding it to a private interface or localhost. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | empty | server, worker, mcp-stdio | OTLP/HTTP collector base URL; empty disables tracing (no-op tracer). |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | empty | server, worker, mcp-stdio | Traces-specific override of the OTLP endpoint. |
| `OTEL_SERVICE_NAME` | per binary | server, worker, mcp-stdio | Resource `service.name` override. |
| `OTEL_SERVICE_VERSION` | `1.0.0` | server, worker, mcp-stdio | Resource `service.version`. |
| `OTEL_SDK_DISABLED` | unset | server, worker, mcp-stdio | `true` forces the no-op tracer. |

See [operations/observability.md](../operations/observability.md) for the
metric catalogue and span names.

The timeouts are Go durations; `0` removes a limit and an invalid value logs a
warning and keeps the default. They also apply to the MCP listener.

### Requests that outlive the HTTP timeouts

These routes are exempt by name, in `internal/transport/http/server.go` and
`internal/transport/mcp/protocol.go`. Every other route has the limits above.

| Route | Why it is long | Limit that still applies |
|-------|----------------|--------------------------|
| `GET /api/v1/inbox/stream` | server-sent events | `HTTP_WRITE_TIMEOUT` per write |
| `GET /api/v1/agent/events/stream` | server-sent events | `HTTP_WRITE_TIMEOUT` per write |
| `GET /api/v1/agent/messages/stream` | server-sent events | `HTTP_WRITE_TIMEOUT` per write |
| `GET /api/v1/agent/messages` | long poll, up to 30 s | `HTTP_WRITE_TIMEOUT` per write |
| `GET /mcp` | server-sent events | `HTTP_WRITE_TIMEOUT` per write |
| `POST /mcp` | tool calls that wait for messages, also in batches | `HTTP_READ_TIMEOUT` for the body, `HTTP_WRITE_TIMEOUT` per write |
| `GET /api/v1/ws` | WebSocket; the upgrade ends the HTTP limits | the hub's ping and write deadlines |
| `POST /api/v1/tasks/{id}/attachments` | upload on a slow connection | `HTTP_TRANSFER_TIMEOUT` |
| `GET /api/v1/attachments/{id}/content` | download on a slow connection | `HTTP_TRANSFER_TIMEOUT` |

The profiling listener (`PPROF_ADDR`) has only the header and idle timeouts,
because a CPU profile takes as long as it is asked to.

### When all database connections are in use

The server answers `503` with code `unavailable` and `Retry-After`. In the
worker, events stay unpublished and deliveries stay due, so both are handled
again. An event's effects are stored together with its published mark, so
handling it again repeats nothing, and it does not count as failed. Automation
alerts and digests stay due. Only an action of a scheduled automation (due date, stale
card) is not repeated: it is recorded on its run as failed and can be retried
from there. Watch
`kanbanos_db_pool_acquire_timeouts_total`.

Worker-adjacent:

| Variable | Default | Consumers | Description |
|----------|---------|-----------|-------------|
| `WORKER_POLL_INTERVAL` | `2s` | worker | Go duration. How often the worker checks for due webhook, email and automation alert deliveries, and for events when no notification arrives. Events normally wake it at once. |
| `AGENT_MESSAGE_RETENTION` | `24h` | worker | Go duration. How long agent messages are kept after they were sent, once they are acknowledged or expired. Also how long an idempotency key is remembered. |
| `DELIVERY_RETENTION` | `2160h` (90 days) | worker | Go duration. How long email, webhook and automation alert deliveries are kept after they were delivered, given up or cancelled. The worker deletes older ones every minute, at most 10,000 per table and minute. Deliveries that still have to be sent are never deleted. `0` keeps everything. An invalid value stops the worker at startup. |
| `WEBHOOK_ALLOWED_CIDRS` | empty | worker | Comma-separated CIDR ranges that webhook deliveries may reach although they are not public, for example `10.20.0.0/16,fd00:1::/32`. By default loopback, private, link-local, carrier-grade NAT, multicast and reserved addresses are refused. List only the receivers' ranges: whoever can configure webhooks can make the worker call any port there and read up to 4 KiB of the answer. An invalid value stops the worker at startup. |

Webhook deliveries connect directly: `HTTP_PROXY` and `HTTPS_PROXY` are ignored.

Email notifications (SMTP). Email is off unless `SMTP_HOST` and `SMTP_FROM`
are set; the worker sends and the server only queues deliveries. Settings are
validated at startup (port range, address syntax, TLS mode, durations), and
the password is never logged -- diagnostics show it masked. A recipient
receives email only when a notification rule targets the `email` channel or
they explicitly enabled it for a type in their preferences.

| Variable | Default | Consumers | Description |
|----------|---------|-----------|-------------|
| `SMTP_HOST` | empty (email off) | server, worker | SMTP server host name or IP. Setting it turns the channel on. |
| `SMTP_PORT` | `587` | server, worker | SMTP port, 1-65535. |
| `SMTP_USERNAME` | empty | server, worker | SASL PLAIN user. Empty skips authentication (relay-only setups). |
| `SMTP_PASSWORD` | empty | server, worker | SASL password. A secret: never logged. Requires `SMTP_USERNAME`. |
| `SMTP_FROM` | empty (required with a host) | server, worker | `From` header, e.g. `KanbanOS <notify@example.com>`. Its address is also the envelope sender. |
| `SMTP_TLS_MODE` | `starttls` | server, worker | `none`, `starttls` (upgrade, port 587) or `tls` (implicit TLS, usually port 465). Certificates are verified against `SMTP_HOST`. |
| `SMTP_TIMEOUT` | `10s` | server, worker | Go duration bounding dial, TLS, auth and data for one send. |
| `EMAIL_MAX_ATTEMPTS` | `5` | worker | Attempts before a delivery is dead-lettered. |
| `EMAIL_BACKOFF_BASE` | `30s` | worker | First retry delay; doubles per attempt. |
| `EMAIL_BACKOFF_MAX` | `1h` | worker | Cap on the retry delay. Must be at least the base. |

Agent event push (see [agent events](../api/agent-events.md#push-to-a-unix-domain-socket)).
Set the same values for the server, which checks a path at registration, and
the worker, which connects and whose check decides. An invalid value is logged
and leaves the feature off. The worker also needs the server's `AUTH_SECRET`.

| Variable | Default | Consumers | Description |
|----------|---------|-----------|-------------|
| `AGENT_EVENT_SOCKET_DIRS` | empty (feature off) | server, worker | Comma-separated absolute directories in which agents may offer sockets. Only sockets below them are ever connected to. |
| `AGENT_EVENT_SOCKET_UIDS` | empty | server, worker | Comma-separated numeric user ids that may own a socket and run its listener, besides the service's own user. |

Setting up the directory:

- Use a directory made for this purpose, for example `/run/kanbanos-agents`.
  Never list a directory that holds other services' sockets, such as `/run`.
- Agents running as the services' user: `install -d -m 0700 -o <service user> /run/kanbanos-agents`.
- Agents running as other users: give each its own subdirectory (owned by the
  agent, group of the service, mode `2750`), let the agent make its socket
  group-writable (mode `0660`), and list the agents' ids in
  `AGENT_EVENT_SOCKET_UIDS`. Connecting needs write permission on the socket.
- `/run` is emptied at boot; recreate the directory with `tmpfiles.d` or
  systemd's `RuntimeDirectory=`.
- In Docker a socket is reachable only if its directory is mounted, at the same
  path, into both the server and the worker container. The image runs as user
  65534, so the agents' user ids must be listed.
- Requires Linux 5.6 or later (`openat2`) and a mounted `/proc`.

stdio token (not an env of the platform services, but of the MCP client
session):

| Variable | Default | Consumers | Description |
|----------|---------|-----------|-------------|
| `KANBANOS_TOKEN` | required for stdio (or `-token` flag) | mcp-stdio | Platform JWT for the calling identity; authenticated once at process start. |

## Reserved / scaffolded (declared in `.env.example`, not yet consumed)

| Variable | Default | Intended consumer | Status |
|----------|---------|-------------------|--------|
| `REDIS_URL` | empty | caching / pubsub | Not used by current code (outbox + Postgres cover events). |
| `WORKER_ENABLED` | `true` | process supervision | The worker is a separate binary; this flag has no effect today. |
| `LOG_FORMAT` | `json` | logger | slog JSON handler is hardcoded; the knob is reserved. |
| `DEFAULT_PAGE_SIZE` | `50` | pagination | Pagination defaults are `50`/`200` in the shared pagination package. |
| `MAX_PAGE_SIZE` | `200` | pagination | Reserved as an env knob. |

## Makefile-level variables

| Variable | Default | Description |
|----------|---------|-------------|
| `DATABASE_URL` | `postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable` | used by `make migrate`, `make migrate-down`, `make seed`, `make mcp-stdio` |
| `HTTP_ADDR` | `:8080` | informational (targets read env at runtime) |
| `AUTH_SECRET` | `dev-secret-change-me` | Makefile default for local runs -- override for anything shared |

## Compose-level configuration

- `AUTH_SECRET: ${AUTH_SECRET:-dev-secret-change-me}` for server/worker:
  export `AUTH_SECRET` on the host for non-default secrets.
- Postgres credentials are fixed (`kanbanos`/`kanbanos`/`kanbanos`) --
  change them for any shared environment and mirror the change in
  `DATABASE_URL` of dependents.
- Add MCP HTTP to compose by adding to the `server` service:

```yaml
  environment:
    MCP_HTTP_ENABLED: "true"
    MCP_HTTP_ADDR: ":8081"
  ports:
    - "8081:8081"
```

## CLI flags (binaries)

| Binary | Flags |
|--------|-------|
| `kanbanos-migrate` | `-database` (env `DATABASE_URL`), `-migrations` (env `MIGRATIONS_DIR`, default `./migrations`), `-dir up\|down\|status` (default `up`), or the direction as the only argument; there is no `-seed` flag -- plain `up` applies `000002_seed_demo` |
| `kanbanos-mcp-stdio` | `-database`, `-auth-secret`, `-token` (env fallbacks: `DATABASE_URL`, `AUTH_SECRET`, `KANBANOS_TOKEN`) |
| `kanbanos-access-report` | `-database` (env `DATABASE_URL`, no default); read-only, see [authorization](../api/authorization.md#checking-access-before-an-upgrade) |
| `kanbanos-bridge` | see [agent bridge](../operations/agent-bridge.md) |
| `kanbanos-server` | env only |
| `kanbanos-worker` | env only |

## Guidance

- Use long random `AUTH_SECRET` values (32+ bytes); rotate deliberately. A
  rotation also changes the handshake secrets of socket subscriptions: agents
  must set `delivery` again to get new ones.
- Keep `LOG_LEVEL=info` in production; `debug` is noisy and can log
  identifiers.
- Only enable `MCP_HTTP_ENABLED` where agents should reach the platform;
  put TLS in front (see [production.md](production.md)).
