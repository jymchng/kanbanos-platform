# Backup and Recovery

All durable state lives in PostgreSQL; every other component is stateless
and replaceable. This page gives a concrete `pg_dump`-based strategy, a
point-in-time-recovery (PITR) note, and a restore drill.

## What to back up

| Object | Method | Cadence |
|--------|--------|---------|
| All tenant data, configuration, events, audit | `pg_dump` (custom format) | nightly base backup |
| WAL segments | `pgBackRest` / `wal-g` / archive_command | continuous (enables PITR) |
| Attachment files | filesystem copy or volume snapshot of `STORAGE_LOCAL_DIR` (default `./data/attachments`), or bucket backup/versioning when `STORAGE_DRIVER=s3` | with each base backup (content-addressed image blobs) |

## pg_dump strategy

```bash
# Nightly logical base backup (custom format, compressed)
pg_dump --format=custom --file=/backups/kanbanos-$(date +%F).dump \
  --no-owner --no-privileges \
  "postgres://kanbanos:SECRET@db-host:5432/kanbanos?sslmode=require"
```

Notes:

- Custom format enables selective restore (`pg_restore --table=tasks`) and
  parallel restore (`pg_restore --jobs=4`).
- Exclude nothing: even the outbox (`domain_events`) and MCP audit tables
  belong in backups -- they are part of the operational record. Attachment
  blobs live outside PostgreSQL: copy `STORAGE_LOCAL_DIR` (or snapshot its
  volume), or back up the `S3_BUCKET` when the S3 driver is used, in the same
  backup window.
- Demo seed (`000002_seed_demo`) should not exist in production; if it does
  (accidentally applied), a restore is also your cleanup path.
- Retention: e.g. 7 daily + 4 weekly + 6 monthly, in immutable storage
  (object store with object lock), encrypted at rest.
- Verify dump integrity (`pg_restore --list`) at creation time.

## Point-in-time recovery (PITR) note

`pg_dump` alone restores to the moment of the dump. For "undo the last 10
minutes" you need WAL archiving:

- Enable `archive_mode = on` with an `archive_command` pushing WAL to
  durable storage (or use `pgBackRest`/`wal-g`, which manage base + WAL).
- Record a restore point before risky operations:
  `SELECT pg_create_restore_point('pre-migration-000003');`
- Recovery: restore the base backup, write a `recovery_signal` +
  `restore_command`, and set a recovery target
  (`recovery_target_time` / `recovery_target_lsn` / named restore point),
  then promote.

RPO/RTO guidance: with nightly dumps + continuous WAL, RPO approaches
minutes; RTO is dominated by restore size and rehearsal quality.

## Restore drill (do this quarterly)

1. **Provision an isolated target** -- a scratch Postgres 16 instance, never
   the production cluster.
2. **Restore the base backup**:

   ```bash
   pg_restore --dbname="postgres://...scratch..." --jobs=4 --no-owner \
     /backups/kanbanos-<date>.dump
   ```

3. **(Optional PITR rehearsal)** replay WAL to a target time and promote.
4. **Run the application against the restore**:

   ```bash
   DATABASE_URL="postgres://...scratch..." AUTH_SECRET="<prod secret>" \
     ./bin/kanbanos-server
   ```

5. **Verify with the smoke checklist**:

   - `GET /api/v1/health` returns ok.
   - Login as an admin: `POST /api/v1/auth/login` (tokens are JWTs over
     `AUTH_SECRET` -- using the production secret proves credential rows
     restored correctly; revocation via `credentials` also applies).
   - Board snapshot renders: `GET /api/v1/boards/{id}/snapshot`.
   - Guarded transition probe on a scratch task (expect
     `invalid_transition` with guard reason when the guard field is absent).
   - `GET /api/v1/activity` returns audit rows (proves audit tables intact).
   - Outbox health: `SELECT count(*) FROM domain_events WHERE published_at
     IS NULL;` -- no unexpected backlog.

6. **Record findings**: duration, missing data, encoding/extension surprises
   (`pg_trgm` extension is created by migration 000001, so a fresh restore
   must run migrations or restore fully -- `pg_restore` of the dump includes
   the extension creation only if the dumping role had rights; verify with
   `pg_restore --list | grep trgm`).

7. **Tear down** the scratch instance.

## Migration-rollforward vs rollback

- `cmd/migrate down` steps back one migration; prefer **forward-fix** plus
  PITR for data errors. Rollback of a migration can lose data created under
  the new schema (documented per-migration in the `.down.sql` files).
- Before applying a migration to production: snapshot (`pg_dump` or
  filesystem snapshot) and note the WAL LSN / create a named restore point.

## Related

- [production.md](production.md) -- where backups fit in the topology.
- [database.md](../development/database.md) -- schema areas being backed up.
- [docker.md](docker.md) -- the `pgdata` volume used by compose.
