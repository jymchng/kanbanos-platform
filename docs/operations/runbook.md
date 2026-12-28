# Operations Runbook

How to deploy, migrate, verify, troubleshoot and scale a KanbanOS instance.
Assumes [deployment/docker.md](../deployment/docker.md) and
[deployment/production.md](../deployment/production.md); environment
variables are in [deployment/configuration.md](../deployment/configuration.md).

All durable state is PostgreSQL; server, worker and MCP stdio are stateless.

## 1. Prerequisites

- PostgreSQL 16 (compose uses `postgres:16-alpine`).
- `AUTH_SECRET`: 32+ random bytes. The API server and MCP stdio refuse to run
  without it; the worker only needs `DATABASE_URL`.
- Docker + Compose, or Go 1.25 with binaries from `make build`.
- The migrations directory shipped with the release.

## 2. Deploy with Docker Compose

Compose is a development/staging convenience, not a production orchestrator.

```bash
export AUTH_SECRET="$(openssl rand -hex 32)"

# 1. Database
docker compose up -d postgres

# 2. Migrations (one-off). No -seed flag -- see section 3.
docker compose run --rm migrate \
  -database "postgres://kanbanos:kanbanos@postgres:5432/kanbanos?sslmode=disable" up

# 3. API and worker. --no-deps avoids re-running the migrate service,
#    whose baked-in command currently passes an undefined -seed flag.
docker compose up -d --no-deps server worker

# 4. Optional web UI (nginx serving the built SPA on :3000)
docker compose up -d --no-deps web
```

Or add an operator-provided `docker-compose.override.yml` that sets the
`migrate` service command to `["-database", "<DSN>", "up"]`, then use
`docker compose up -d --build postgres migrate server worker` normally.
Without Docker, run the same binaries directly: `make build`, then
`kanbanos-migrate ... up`, the server with `AUTH_SECRET`, and the worker.

MCP Streamable HTTP is **off** in compose. Add `MCP_HTTP_ENABLED: "true"` and
`MCP_HTTP_ADDR: ":8081"` to the server service, publish the port, or use MCP
stdio from a client host.

## 3. Migrate and seed

```bash
./bin/kanbanos-migrate -database "$DATABASE_URL" up        # apply pending
./bin/kanbanos-migrate -database "$DATABASE_URL" -dir down  # revert latest
```

Defined flags today: `-database` (`DATABASE_URL`), `-migrations`
(`MIGRATIONS_DIR`, default `./migrations`) and `-dir up|down`. Versions are
tracked in `schema_migrations`; each migration runs in a transaction.

- `migrations/000002_seed_demo` is the demo data, and a plain `up` applies it
  on a fresh database. Convenient in development, unacceptable in production.
- The Makefile and compose file pass `-seed up` in places, but the runner
  does **not** define `-seed`: those commands exit with
  `flag provided but not defined: -seed` before touching the database. Use
  `up` (which already includes the seed), or re-run the idempotent
  `000002_seed_demo.up.sql` with `psql`.
- For production, exclude the demo seed: pass a migrations directory with
  `000001_init` and later production migrations but not `000002` via
  `-migrations`, and never run the full directory against that database. Or
  initialize with `000001_init.up.sql` and record version 1 in
  `schema_migrations`.
- Back up first (section 6); prefer forward fixes plus point-in-time recovery
  over `down` for data errors.

## 4. Health checks

| Check | Command | Expected |
|-------|---------|----------|
| API + DB | `curl -s http://localhost:8080/api/v1/health` | HTTP 200 with `"status":"ok"`; `degraded` is HTTP 200 too, see [failures](#5-common-failures) |
| Login | `curl -s -X POST http://localhost:8080/api/v1/auth/login -H 'Content-Type: application/json' -d '{"tenant_slug":"acme","username":"alice","password":"password123"}'` | A JWT (demo credentials, development only) |
| Worker | `docker compose logs worker` | `worker started`, then no repeating errors |
| Outbox lag | `psql "$DATABASE_URL" -c "SELECT count(*) FROM domain_events WHERE published_at IS NULL;"` | Small/steady, not monotonically growing |
| MCP HTTP | `curl -s -X POST http://localhost:8081/mcp -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}'` | JSON-RPC result with `serverInfo.name = kanbanos` |

Compose has no HTTP healthcheck for the server; wire `/api/v1/health` into
your orchestrator.

## 5. Common failures

| Symptom | Likely cause | Fix |
|---------|--------------|-----|
| `AUTH_SECRET must be set` at startup | Missing signing secret | Export it everywhere JWTs are verified |
| `connect failed` / `postgres ping failed` | Bad DSN, DB down, wrong service name | Check `DATABASE_URL`, wait for the healthcheck, `pg_isready -U kanbanos` |
| `flag provided but not defined: -seed` | Compose/Makefile pass a flag the runner lacks | Drop it; `up` already applies `000002`, or use the override |
| Server/worker never start after compose up | The `migrate` service failed and they wait for its success | Migrate as above, then `up -d --no-deps server worker` |
| Worker ends at startup, or health is `degraded`, and the log says `the database lacks tables or columns that this version needs` | The migrations did not run, or not all of them | Run them (`cmd/migrate up`), then start the worker. `missing` in the log names what is lacking. The worker refuses to start because every event would fail; meanwhile events wait in the outbox. The server starts, since most of it works. More than needed is fine, so an older version runs on a newer schema |
| Login 401 | Wrong slug/user/password, inactive identity, revoked credential | Check the tenant slug and `GET /identities/{id}/credentials` |
| 403 with a reason | Policy denial: RBAC miss, ABAC deny, out-of-scope membership | Read `reason`/`matched_rules`; check roles, memberships, `GET /policies/rules` |
| 409 `concurrency_conflict` | Stale `expected_version` | Reload and retry with the current version |
| 404 or `tenant_mismatch` | Id from another tenant or archived | Use ids from the token's tenant |
| MCP HTTP refused | `MCP_HTTP_ENABLED` false or wrong address | Enable it and publish the port |
| MCP 401 | Expired JWT, secret mismatch, revoked credential | Re-mint with the current secret; check the credential |
| MCP stdio exits | Invalid `KANBANOS_TOKEN`, wrong secret, revoked credential | Mint a fresh JWT ([mcp/setup.md](../mcp/setup.md)) |
| MCP `rate_limited` (-32000) | Tool calls exceeded the per-identity/session bucket | Back off for `retry_after_ms`; raise `MCP_RATE_LIMIT_RPS`/`MCP_RATE_LIMIT_BURST` or disable for trusted clients |
| Metrics port in use | `METRICS_ADDR` already bound (e.g. another server) | Change or unset `METRICS_ADDR` |
| WebSocket drops via proxy | Missing upgrade headers or short timeout | Forward `Upgrade`/`Connection`, disable read timeout on `/api/v1/ws` |
| 503 `unavailable` with `Retry-After` | All database connections stayed in use for `DB_ACQUIRE_TIMEOUT` (`kanbanos_db_pool_acquire_timeouts_total` rises) | Look for slow queries or a slow dependency first; then raise `DB_MAX_CONNS` within PostgreSQL's `max_connections` |
| Uploads return 413 `quota_exceeded` | Tenant byte quota or per-task attachment cap reached | Delete attachments or raise `STORAGE_TENANT_QUOTA_BYTES` / `STORAGE_MAX_ATTACHMENTS_PER_TASK` |
| Uploads fail with "attachment storage is not configured" | Server started with a broken storage driver | Fix `STORAGE_*`/`S3_*`; startup errors name the exact variable |
| Orphaned attachment files keep growing | Worker down or `STORAGE_GC_ENABLED=false` | Check worker logs for `attachment garbage collection`; GC runs at startup and every `STORAGE_GC_INTERVAL` with a `STORAGE_GC_GRACE` safety window |
| Automations vanish but outbox is empty | Worker down, or handler errors already marked the batch published | Restart the worker and read its logs; lag alone will not show it |

## 6. Backup and restore

PostgreSQL is the only state. The full strategy is in
[backup-and-recovery.md](../deployment/backup-and-recovery.md).

- Nightly `pg_dump --format=custom` plus WAL archiving for PITR. Back up
  everything, including the outbox and MCP audit tables. Attachment blobs
  live outside PostgreSQL: back up `STORAGE_LOCAL_DIR` (default
  `./data/attachments`) or the `S3_BUCKET` in the same window.
- Rehearse restores quarterly against an isolated Postgres: start the server,
  then check health, login, a board snapshot, a guarded transition and the
  audit trail.
- `docker compose down` keeps `pgdata`; `down -v` destroys it.

## 7. Logs and worker operations

- Server and worker log structured JSON via `log/slog` on stdout. `LOG_LEVEL`
  (server) controls verbosity. Key lines: `http listening`,
  `mcp http listening`, `worker started`, plus automation/notification/consume
  errors.
- The worker waits for outbox notifications, polls every
  `WORKER_POLL_INTERVAL` (2s) as a fallback and runs a due-date scan every
  minute. Restarts are safe; multiple workers are safe.
- When automations, notifications or webhooks go missing, look at "What did not
  run" in the settings, or for all tenants at
  `SELECT tenant_id, step, event_type, status, count(*), max(last_error) FROM
  event_step_failures GROUP BY 1, 2, 3, 4;`. The full errors are in the worker's
  log as `event step failed`. Fix the cause, then use "Try again". Outbox lag
  does not reveal such failures. Alert on `kanbanos_event_steps_given_up > 0`.
- `psql "$DATABASE_URL" -f scripts/foreign-references.sql` lists workspace,
  board, node and task ids that do not belong to the tenant of their row. New
  requests cannot store them; older rows are left alone. It only reads. For a row
  marked `another tenant`, correct the id or delete the row; `nowhere` means
  that the record is gone. It scans the whole tables, so run it at a quiet time.
- `psql "$DATABASE_URL" -f scripts/incomplete-writes.sql` lists what operations
  that failed halfway left behind before they were all or nothing. It only reads:

  | `problem` | What to do |
  |-----------|------------|
  | configuration without a version | Create or import the key again; that takes the record over. |
  | published configuration without effect | Save a new draft with the same document and publish it. |
  | person who cannot sign in | Register the person under another username; the API cannot add a password to an identity. API keys can be issued for it. |
  | agent without a profile, agent without a token | If the agent should work, issue a token, or register one under another name. An agent identity made with `POST /identities` has no profile on purpose. |
  | tenant without a workspace | Create a workspace in it. |

- Useful queries: outbox backlog
  (`SELECT count(*) FROM domain_events WHERE published_at IS NULL;`),
  automation runs by status (`SELECT status, count(*) FROM automation_runs
  GROUP BY status;`) and recent audit volume (`SELECT count(*) FROM
  audit_events WHERE at > now() - interval '1 hour';`).
- Audit/MCP trails: `audit_events`, `mcp_tool_invocations`,
  `mcp_resource_access`; REST surface `GET /api/v1/activity`.

## 8. Rotating secrets and credentials

**`AUTH_SECRET`** rotation invalidates every outstanding token at once: set
the same new value on the API server and every MCP stdio process, restart,
then have users log in again and agents re-mint tokens. There is no dual-key
grace period. Never commit it; inject it from a secret manager.
**Agent/API credentials**: create a new credential, switch the client to a JWT
bound to it, then revoke the old one (`DELETE /api/v1/credentials/{id}`);
revocation takes effect on the next request.
**Database credentials**: change the role password, update `DATABASE_URL`
everywhere (server, worker, migrate jobs, stdio) and restart. Compose's fixed
`kanbanos`/`kanbanos` credentials must change in any shared environment.

**Demo credentials**: `password123` and the seeded agent token prefixes must
never reach production; do not apply `000002_seed_demo` there.

## 9. Scaling notes

- **API servers**: stateless; run N replicas behind the proxy. PostgreSQL is
  the only shared state, and WebSocket clients on one server see events from
  another because subscriptions and replay read the outbox. **MCP HTTP** is
  served by the same fleet on `MCP_HTTP_ADDR`; **MCP stdio** is one process
  per client, connecting straight to PostgreSQL.
- **Workers**: run N; `SKIP LOCKED` distributes batches. The due-date scan
  runs per worker; a reminder's id is derived from the card, the assignee and
  the due date, so it is stored once.
- **Migrations**: once per release, never concurrently.
- **PostgreSQL**: the bottleneck and the single point of state. Size it, keep
  its indexes, back it up, and use read replicas only for read-heavy
  analytics. Scrape the `/metrics` endpoints on `METRICS_ADDR` from the
  server and worker for HTTP/MCP/outbox/pool counters, and keep logs, audit
  tables and outbox lag as the deep-dive sources
  ([observability](../operations/observability.md)).

## 10. Release checklist

1. CI green: `gofmt -l .` empty, `go vet ./...`, `go test ./...` (and `-race`
   for concurrency changes).
2. Build and push the image; back up the database and note a restore point.
3. Run migrations as a separate, single job.
4. Roll servers, then workers (mixed versions are tolerated; the outbox
   decouples them).
5. Post-checks: `/api/v1/health`, a login probe, outbox lag, one MCP
   `initialize` round-trip; watch logs for one outbox cycle before standing
   down.
