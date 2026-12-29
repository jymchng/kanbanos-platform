# Database

PostgreSQL 16 is the single system of record: domain data, configuration
documents, the event outbox, and MCP audit records. One schema, defined in
`migrations/000001_init.up.sql` (demo data in `000002_seed_demo.up.sql`),
managed by `cmd/migrate`.

## Schema overview by area

| Area | Tables | Notes |
|------|--------|-------|
| Tenancy | `tenants`, `workspaces` | tenant `config` jsonb carries terminology/locale |
| Identity | `identities`, `credentials`, `memberships` | credentials hold PBKDF2 hashes + status (revocation); memberships carry `resource_type/resource_id/role_keys` |
| Configuration | `configuration_definitions`, `configuration_versions` | immutable versions, `document` jsonb |
| Hierarchy | `hierarchy_node_types`, `hierarchy_relationship_rules`, `hierarchy_nodes`, `hierarchy_node_relationships` | materialized `path` + `depth` on nodes |
| Entities | `entity_type_definitions`, `entities`, `entity_relationships` | `attributes` jsonb validated against type schemas |
| Boards | `board_types`, `board_definitions`, `board_views` | `columns/swimlanes/wip/allowed_views/card_fields` jsonb |
| Workflow | `workflow_definitions` (published snapshots), `workflow_instances`, `workflow_transition_history` | history append-only |
| Tasks | `workspace_sequences` (per-workspace numbering), `tasks`, `task_relationships`, `task_comments` (threads + resolution; `automation_*` for a comment by a rule, unique per card, rule, run and action), `task_attachments`, `task_reviews`, `task_handoffs` | `attributes/tags/assignee_ids` jsonb, optimistic `version` |
| Tags | `tag_categories`, `tags`, `tag_bindings` | `tag_bindings` is for entities and nodes; a card has its tags in `tasks.tags` |
| Policy | `roles`, `policy_rules` | role permissions jsonb; ABAC rules |
| Agents | `agent_profiles`, `agent_capabilities`, `agent_executions`, `agent_delegations`, `agent_presence`, `agent_presence_events` | executions carry `logs/token_usage/cost_info` jsonb; presence is heartbeat state plus an append-only event log |
| Automation | `automation_definitions`, `automation_runs` | `trigger/conditions/actions/execution_policy` jsonb |
| Events | `domain_events`, `event_subscriptions` | outbox with `seq` + `published_at` |
| Analytics | `card_state_changes`, `card_completions` | derived from `domain_events` by a trigger (below) |
| Notifications | `notifications`, `notification_rules` | in-app inbox (recipient/type and partial-unread indexes from 000003) |
| Integrations | `webhook_endpoints`, `webhook_deliveries` | signed delivery with retry/backoff, dead-letter records |
| Audit / MCP | `audit_events`, `mcp_sessions`, `mcp_tool_invocations`, `mcp_resource_access` | full MCP call audit |
| Migrations | `schema_migrations` | runner bookkeeping |

## JSONB usage rules

1. **Schemas are JSONB documents; operational attribute bags are JSONB.**
   Configuration `document`, board `columns`, task `attributes`, node
   `metadata`, automation definitions, and agent `token_usage` are jsonb --
   the price of full configurability.
2. **Fixed columns for anything filtered, joined, or audited.** `state_key`,
   `type_key`, `workflow_key`, `priority`, `version`, `tenant_id` are real
   columns. JSONB holds what varies per tenant; identity and access paths
   never hide in JSONB.
3. **Partial and GIN indexes** cover jsonb access (below); unindexed jsonb
   queries are avoided in hot paths.
4. **No jsonb for money or legal audit trails** -- history/audit rows keep
   discrete columns (`from_state`, `to_state`, actor fields).
5. Payloads are validated in Go (attribute schemas, validators) before
   storage; the database trusts the application.

## Indexing strategy

Representative indexes from `000001_init.up.sql`:

- **Tenant-first composites** on every major table, e.g.
  `tasks(tenant_id, workspace_id, state_key)`, `tasks(tenant_id, board_id,
  archived_at)`, `identities(tenant_id, type)`,
  `memberships(tenant_id, resource_type, resource_id)`.
- **Board reads**: `tasks(tenant_id, board_id, number DESC) WHERE
  archived_at IS NULL` (000020) is the ordered path for board-scoped queries
  -- one board's live cards, newest first. State filters arrive as
  `state_key = ANY($n)` and are applied to the indexed rows in number order
  instead of forcing a sort. When `workspace_id` is also present (the board
  snapshot page), the planner may use the workspace unique index
  `tasks(tenant_id, workspace_id, number)` instead; it still walks that index
  backward in number order, so there is no Sort either way. `tasks_board_idx`
  remains for board-wide archived lookups.
- **GIN on jsonb** (`jsonb_path_ops`): `tasks_assignee_gin` +
  `tasks_tags_gin` (assignee/tag filters), `entities_attributes_gin`
  (attribute queries). This operator class serves containment (`@>`) but not
  `?`/`?|`, so the task filters are written as
  `assignee_ids @> ANY($n::jsonb[])` with one-element arrays.
- **Trigram fuzzy text**: extension `pg_trgm` created at migration time;
  `tasks_title_trgm USING GIN (title gin_trgm_ops)` powers `q=` task search
  (000001 for fresh databases, re-asserted by 000017 so already-migrated ones
  get it too); hierarchy node search uses the name columns with ILIKE +
  composites. On a 100k-task table a selective 3-char search drops from a
  ~38 ms sequential scan to a ~0.3 ms bitmap index scan, and a common term
  matching 10k rows from ~36 ms to ~13 ms.
  The search also matches the description, and an `OR` can use indexes only
  when every arm has one, so 000045 adds `tasks_description_trgm`. Terms
  shorter than three characters cannot use a trigram index.
- **Building `tasks_description_trgm` blocks writes to `tasks`** (reads
  continue) until migration 000045 commits: about 3 s for 50k cards with
  ~440-character descriptions on a 4-core VM (39 MB table, 18 MB index).
  Expect longer with more text. To avoid the pause on a large table, run
  `CREATE INDEX CONCURRENTLY tasks_description_trgm ON tasks USING GIN
  (description gin_trgm_ops);` before migrating and check that it is valid
  (`pg_index.indisvalid`); the migration then skips the build.
- **Board text search**: `tasks_card_text_trgm` (000053) is a trigram index on
  the text a card shows (title, number, type, priority, state, "cancelled" and
  tags, joined by spaces). `cardTextExpr` in `task_repo.go` must repeat the
  indexed expression exactly. On a board with 25k of 50k cards, a search with
  20 matches drops from about 55 ms to 2 ms per query. Terms shorter than three
  characters, and terms that many cards match, are still answered by reading
  cards newest first.
  Text searches run without a kept plan (`taskQueryArgs`): with one, PostgreSQL
  settles on a plan that does not use the index.
  Building it blocks writes to `tasks` (reads continue) for about 0.7 s with
  50k cards (4 s on an overloaded machine); the index is 10 MB. It adds about 0.02 ms to an update of a card
  (0.24 to 0.26 ms) and 0.07 ms to an insert (0.17 to 0.24 ms), and about 4 KB
  of WAL to an insert. To avoid the pause on a large table, run the two
  statements of the migration by hand first, with `CREATE INDEX CONCURRENTLY`,
  and check that the index is valid.
- **Materialized path**: `hierarchy_nodes(tenant_id, path
  text_pattern_ops)` makes `path LIKE '/prefix/%'` subtree queries
  index-range scans (see [hierarchy engine](../architecture/hierarchy-engine.md)).
- **Board activity**: `domain_events(tenant_id, aggregate_id, occurred_at DESC)`.
  The page query first finds a time floor from the newest task events, then
  range-scans events, comments and transitions of the board's cards from that
  floor on (`internal/infrastructure/postgres/activity_repo.go`). When the floor
  lies among the tenant's newest 2,000 events, comments and transitions are read
  by time through `task_comments_created_idx`, `task_comments_resolved_idx` and
  `wf_history_time_idx` (000057) instead of by card, so a page does not cost more
  on a board with more cards. Building the three blocks writes to their tables
  (reads continue); the migration says how to avoid that.
- **Board dependencies**: read through the unique
  `task_relationships(from_task_id, to_task_id, type_key)` index with the
  board's card ids, so other boards' links are never read. A truncated snapshot
  passes only the cards it returns.
- **Plans per board**: task queries with a board or a text run without a kept
  plan (`taskQueryArgs`). PostgreSQL would otherwise settle on one plan for a
  board of average size, which reads and sorts every card of a large one.
- **Analytics**: `card_state_changes` has one row for each event that changed a
  card's state, `card_completions` one for each completion with the card's
  creation, start and next reopening. `GET /analytics` counts the first per day
  and lists the second, instead of replaying every event of the tenant. The
  trigger `domain_events_card_flow` calls `refresh_card_flow(uuid[])` (last defined in 000066) in the
  transaction that writes an event: it locks the card, replays its events in the
  order of `occurred_at` and writes the rows that differ. So a late event, a
  reopening or a second completion also corrects older rows, and a deleted card
  takes its rows along. `domain_events` stays the source: after changing or
  deleting events by hand, run
  `SELECT refresh_card_flow(ARRAY(SELECT id FROM tasks WHERE tenant_id = '…'))`.
- **Outbox**: partial index `domain_events(seq) WHERE published_at IS NULL`
  keeps the consumer's fetch cheap as the table grows.
- **Uniqueness**: `identities(tenant_id, username)` / `(tenant_id, email)`
  are partial unique indexes (ignoring empty values); configuration keys are
  unique per `(tenant_id, domain, key)`.
- **Hot lookups**: `workflow_definitions(tenant_id, key, version DESC)`,
  `wf_history(tenant_id, task_id, at DESC)`, `credentials(identity_id)`,
  audit indexes on `(tenant_id, at DESC)` and resource/actor.

## Tenant isolation approach

- **Application-level scoping is the primary mechanism**: every repository
  query filters `tenant_id` taken from the authenticated context, never from
  request data. Services pass `tenantID` explicitly and handlers cannot
  bypass it.
- Identity rows are unique per tenant; numbers (`tasks.number`) are
  per-workspace via `workspace_sequences`.
- **Optional RLS note**: PostgreSQL row-level security (`tenant_id =
  current_setting('app.tenant_id')`) is a viable defense-in-depth layer and
  a natural fit for the pgx connection-pool setup (set the setting per
  transaction). It is **not enabled today**; the honest current guarantee is
  the application-scoping discipline plus audit trails. Adding RLS later
  requires no schema changes.

## Materialized path (recap)

`hierarchy_nodes.path` = `/rootId/.../ownId/`, `depth` = segment count - 1.
Subtrees via prefix match, ancestors by parsing the path, moves rewrite the
subtree in one transaction. Rationale and trade-offs:
[hierarchy engine](../architecture/hierarchy-engine.md).

## Migration workflow

```bash
make migrate         # apply pending
make migrate-down DATABASE_URL=...   # revert the last one; there is no default database
make seed            # demo seed; 000002_seed_demo is part of a plain `make migrate`
```

Migrations: `000001_init` (schema), `000002_seed_demo`, then feature
migrations `000003` through `000032` -- for example `000003_agent_comms`
(mention/inbox indexes), `000004_review_handoff` (`task_reviews`,
`task_handoffs`), `000005_threads_presence` (comment threading/resolution
columns, `agent_presence`, `agent_presence_events`), `000006_cancel_card`
(cancellation metadata), `000009_webhooks_mcp_push` (webhook signing
secret + `webhook_deliveries` queue), `000011_agent_event_subscriptions`
(agent event subscriptions and deliveries), `000018_remove_placeholder_tasks`,
`000023_cycles`, `000030_automation_routing_audit`,
`000031_notification_inbox_unread_type_idx` and `000032_tenant_feature_flags`.

- New migrations: `migrations/000NNN_name.up.sql` + `.down.sql`, applied in
  lexical order, tracked in `schema_migrations`.
- After a migration that adds or removes a table or column, update
  `internal/infrastructure/postgres/schema.txt`, which server and worker compare
  with the database at start: `UPDATE_SCHEMA_LIST=1 go test ./tests/integration
  -run TestSchemaListMatchesTheMigrations` on a freshly migrated database.
- Never edit `000001`/`000002`; they ship as the verified baseline
  ([AGENTS.md](../../AGENTS.md)).
- The runner is a small Go binary (`cmd/migrate`), not a third-party tool --
  no external dependency, same connection semantics as the app.
