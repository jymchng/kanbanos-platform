# REST API Reference

Base path: `/api/v1`. All responses are enveloped:

```json
{"data": ..., "meta": {...}}
```

Errors use `{"data": {"error": {"code", "message", "details"}}}` with codes:
`not_found | unauthorized | forbidden | validation_failed | conflict |
invalid_transition | configuration_invalid | tenant_mismatch |
concurrency_conflict | rate_limited | unavailable | internal_error`.
`unavailable` (`503`) means the database was too busy: wait for the seconds in
`Retry-After` and send the request again. For `internal_error` the message says
nothing about the cause; the server log has the full error under the
`X-Request-ID` of the response.
An error about one request field names it in `details.field` as a JSON path, such
as `name`, `columns[2].key` or `attributes.owner`. Not every such error does yet.

Authentication: `Authorization: Bearer <jwt>` on every endpoint except
`GET /health` and `POST /auth/login` (see
[authentication](authentication.md)). Optional `X-Workspace-ID` header adds
workspace context. List endpoints accept `limit`/`offset` (default limit 50,
max 200) and return `meta: {total, limit, offset}`. `GET /tasks` also accepts
an opaque `cursor`: when present, `offset` is ignored and the page is
keyset-paginated over the selected order (`sort=number|created_at|priority` (or `votes` offset-only),
`order=asc|desc`, default number descending) with an id tiebreaker in the same
direction, returning `meta: {total, limit, has_more, next_cursor}`. A cursor
is bound to the sort/order that produced it. Offset task pages include
`next_cursor` for their last row, so a client can switch to keyset paging for
deep pages.

## Auth and self

### POST /auth/login (public)

```bash
curl -s -X POST http://localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"tenant_slug":"acme","username":"alice","password":"password123"}'
```

```json
{"data": {"token": "<jwt>", "identity": {"id": "a1000000-...", "type": "human",
 "username": "alice", "display_name": "Alice Admin", "tenant_id": "a0000000-...",
 "tenant_slug": "acme"}}, "meta": {}}
```

Tokens are valid 24h and bound to the active password credential (`jti`).

### GET /me

Returns the authenticated identity (identity resolved from the JWT).

### GET /health (public)

Liveness probe with `status` and `version`. `status` is `degraded` when the
database does not answer or lacks a table or column that this version needs. The
answer is HTTP 200 all the same, because such a server mostly works.

## Tenants and workspaces

```
GET|POST /tenants            GET|PUT /tenants/{id}
GET|PUT  /tenants/{id}/reading   limit reading to roles, with a preview of who loses what
GET|POST /workspaces         GET /workspaces/{id}
GET      /feature-flags      GET|PUT|DELETE /feature-flags/{key}
```

Tenant feature flags have `mode` `default|off|on|rollout` and a rollout
`percentage`. Rollout uses a deterministic FNV bucket of tenant + flag, so the
same tenant always gets the same decision and N% enables exactly buckets
0..N-1. `default` inherits the platform catalogue default; a missing override
is `default`. `GET /feature-flags` is readable by any authenticated identity in
the tenant because the web feature gates resolve from it; `PUT`/`DELETE`
require `configure`. Resolution is cached per process for a short TTL (30s by
default) and invalidated immediately on every local write, so another
instance's change becomes visible without a restart.

Callers only see their own tenant (any other id is `404`), and `POST /tenants`
is reserved for the platform operator. Required permissions for this section
and the next: [authorization](authorization.md#tenant-administration).

`PUT /tenants/{id}` and `PUT /boards/{id}` take an optional `expected_version`,
the `version` you read. If someone else saved since, they answer 409 and change
nothing: see [concurrent updates](concurrent-updates.md).

Tenant shape: `{id, name, slug, description, status, config, version}` -- `config`
carries the terminology map, `locale` (a BCP 47 tag the web app formats dates
and numbers with; stored as given, not validated) and `timezone`. Workspace: `{id, tenant_id, name, slug,
description, version}`.

## Identities, credentials, memberships

```
GET  /identities?type=&q=&cursor=&limit=&ids=  GET|PUT /identities/{id}
POST /identities                         (cursor opts into keyset pages; q searches the directory)
POST /identities/{id}/credentials {type: api_key|agent_token, name, ttl_hours}
GET  /identities/{id}/credentials
DELETE /credentials/{id}          (revocation)
GET|POST /memberships             DELETE /memberships/{id}
```

`GET /memberships` adds `resource` to each item: `{name, path, archived}`, with
the names above it from the workspace down. It is left out for a tenant
membership and when the workspace, node or board no longer exists.

Identity: `{id, tenant_id, type: human|agent|service_account, username,
display_name, email, avatar_url, description, status, metadata}`.

Credential creation returns the plaintext secret **exactly once**:

```json
{"data": {"credential": {"id": "c1...", "type": "agent_token", "prefix": "ak_...",
          "status": "active", ...}, "secret": "<shown once, stored hashed>"}}
```

Note: the stored secret is a PBKDF2 hash of the returned value; the
transports authenticate with JWTs whose `jti` references this credential --
see [authentication](authentication.md) for how the pieces fit.

Membership: `{id, workspace_id, identity_id, resource_type:
tenant|workspace|hierarchy_node|board, resource_id, role_keys[]}`.

## Configuration engine

```
GET|POST /configurations?domain=&workspace_id=
GET      /configurations/{id}
PUT      /configurations/{id}/draft     {document, change_summary}
POST     /configurations/{id}/publish   {change_summary}
GET      /configurations/{id}/versions | /versions/{version}
GET      /configurations/{id}/effective | /validate
GET      /configurations/{id}/diff?from=&to=
POST     /configurations/import
GET      /configurations/export?domain=
```

Validation failures return `configuration_invalid` with `details.issues` =
`[{path, code, message}]`. Domains: `hierarchy_schema | entity_type |
board_type | workflow | task_type | automation | policy | naming | template |
view`. See [configuration engine](../architecture/configuration-engine.md).

## Hierarchy engine

```
GET  /hierarchy-schemas/{schemaID}/node-types | /rules
GET  /hierarchy/search?workspace_id=&q=
POST /hierarchy-nodes            {workspace_id, schema_id, node_type_key,
                                  parent_id, name, description, metadata}
                                 # with parent_id, workspace_id may be left out;
                                 # another workspace than the parent's is a 400
GET|PUT|DELETE /hierarchy-nodes/{id}
POST /hierarchy-nodes/{id}/move        {new_parent_id, position}
POST /hierarchy-nodes/{id}/restore
GET  /hierarchy-nodes/{id}/children|ancestors|descendants|relationships
POST /hierarchy-node-relationships     {from_node_id, to_node_id, rel_type, metadata}
```

Node shape: `{id, node_type_key, parent_id, name, metadata, path, depth,
position, archived_at}`. `DELETE` archives (soft), `restore` unarchives,
`move` reparents with subtree path rewrite (cycle-safe).

## Boards and views

```
GET|POST /boards?workspace_id=&q=   GET|PUT|DELETE /boards/{id}
GET /boards/{id}/snapshot?limit=&include_cancelled=
GET /boards/{id}/export              # portable JSON: board + your saved views
POST /boards/import                 # {workspace_id, conflict, dry_run, document}
GET|POST /views                     PUT|DELETE /views/{id}
```

**Board transfer (cards #74, #90).** `GET /boards/{id}/export` returns
`{format:"kanbanos.board", format_version:2, exported_at, board, saved_views}`
with no ids, tenant/owner fields, timestamps or credential-looking config
values. `POST /boards/import` validates the document (format version,
workflow, columns, sharing) and returns a dry-run diff or applies it in one
transaction. A board can be imported again from any export while its workflow
still has the states of its columns: keys may contain dashes, and an owner node,
view type or view config that cannot be kept is left out or replaced and named
in that action's `reason`.
`conflict` is `rename` (default), `replace` or `skip`; each board/saved-view
action is reported separately. `replace` stores the document's board settings but
not its key, and the board keeps its owner node unless the document names another
one in the workspace. A board with cards cannot get another `workflow_key` that
way (`409`), because its cards would keep states the new columns do not have; use
`rename`, or empty the board first. Dry runs never write. Version 1 documents
(`kanbanos.board/v1` or no `format_version`) still import with a warning and
are upgraded to v2; newer versions preview with a warning but are rejected for
import until the server supports them.

Board definition (abridged): `{key, name, type_key, workflow_key, task_types,
owner_node_id, columns:[{key, label, state_keys, position, wip_limit, color,
collapsed_by_default}], swimlanes:{mode, field_key}, wip, default_view,
allowed_views, card_fields, version}`.

**Updating a board.** `PUT /boards/{id}` changes the fields you send. A field
that is left out or `null` keeps its value, and one sent empty (`""`, `[]`) is
cleared. The same goes for each option inside `swimlanes` and `wip`; clear
`wip.board_level` with `null`. `columns` is replaced as a whole, and an empty
`allowed_views` means kanban, table and list. `default_view` must be one of the
allowed views. `workflow_key` is refused with `409` while the board has cards.
`key`, `workspace_id`, `type_key`, `owner_node_id` and `filters` cannot be
changed here and are ignored. An update that changes nothing keeps the version.

Until card #397 a field that was left out was cleared, and `workflow_key`,
`default_view` and `allowed_views` were ignored. A client that clears a field by
leaving it out must now send it empty. A client that sends a workflow or view
other than the stored one now changes it, or gets an error.

**Board authorization** goes through the policy service like every other
resource: reads (`GET /boards`, `GET /boards/{id}`, snapshot) require `view`,
while definition writes require `configure` (`POST`, `PUT`) or `archive`
(`DELETE`). Human and agent identities are treated the same -- an agent with
an admin role can create a board. A denied call returns `403 forbidden` with
the policy reason in `details`.

`POST /boards` validates `workspace_id`, `key` (lowercase snake_case),
`name`, a published `workflow_key`, columns that project known workflow
states, and `default_view`/`allowed_views`. A duplicate key in the workspace
returns `409 conflict`.
An `owner_node_id` must be a node of the same workspace on which the caller has
`configure`. An import follows the same rule, but leaves out an owner node that
the target workspace does not have and says so in the action's `reason`; a
replaced board then keeps its owner.

Saved views (`board_views`): `{id, tenant_id, board_id, owner_id, name,
view_type, config, sharing, shared_with, created_at, updated_at}`. `GET /views`
takes `board_id` and returns the caller's views plus views shared with
`workspace`/`tenant`. `POST /views` creates one (owner = caller). `PUT
/views/{id}` is a partial update (`name`, `view_type`, `config`, `sharing`,
`shared_with`) allowed only for the owner. `view_type` is `kanban` (default),
`table`, `list` or `calendar`; `board` is accepted for `kanban`. `DELETE /views/{id}` removes it,
also owner-only.

Snapshot:

```json
{"data": {"definition": {...},
  "columns": [{"column": {"key": "in_progress", "wip_limit": 4},
               "cards": [{"id": "...", "number": 42, "title": "...",
                          "type_key": "bug", "state_key": "implementation",
                          "priority": "high", "assignee_ids": [...],
                          "agent_id": null, "tags": ["go"],
                          "due_date": "...", "fields": {"pr_url": "..."},
                          "position": 1.0, "version": 7}],
               "card_count": 3, "wip_usage": 3, "wip_limit": 4, "over_limit": false}],
  "total": 9, "limit": 1000, "truncated": false}}
```

A snapshot holds up to `limit` cards: 1000 by default, 2000 at most (larger
values are lowered to 2000). The 200-row page limit of `GET /tasks` does not
apply. When the board has more cards, `truncated` is `true` and only the newest
`limit` cards (highest number first) are in `columns`. `total`, `card_count`,
`wip_usage` and `over_limit` always cover every card on the board;
`wip_usage` leaves out cancelled cards. Cards that await triage are not board
cards yet: they are in none of these numbers, only in `hidden_pending_triage`. `dependencies`
and `links` hold the relationships between the cards in `columns`.

The snapshot accepts card filters, which search every card of the board and not
only its newest: `type`, `priority`, `assignee`, `tag`, `milestone`,
`component_id` and `fix_version_id` (repeat one for alternatives),
`unassigned=true` (with `assignee`, cards that match either), `cancelled` and
`q`. Unlike on `GET /tasks`, `q` is plain text matched against what a card
shows: title, number, type, priority, state, tags and assignee names, not the
description. In a filtered snapshot `columns`, `card_count`, `total` and
`truncated` describe the matching cards, `wip_usage` and `over_limit` still
cover the whole board, and `dependencies`, `links` and `hidden_pending_triage`
are left out.

## Workflows and task types

```
GET /workflows                  GET /workflows/{key}
GET /tasks/{id}/transitions     GET /tasks/{id}/history
GET /tasks/{id}/timeline?kind=&since=&until=&limit=&offset=
GET|POST /tasks/{id}/reactions  # POST {target_type: task|comment, target_id, emoji}
GET|POST /task-types
```

`GET /tasks/{id}/transitions` entries carry `allowed` and, when the caller may
not execute the transition, `denied_reason`. Executing it anyway returns 403:

```json
{"data": {"error": {"code": "forbidden",
  "message": "forbidden: transition \"approve\": denied for assignees of the task",
  "details": {"transition_key": "approve", "matched_rules": ["deny:assignee"],
              "reason": "denied for assignees of the task"}}}}
```

Workflow definition document shape: see
[workflow engine](../architecture/workflow-engine.md). Task types carry
`workflow_key`, `required_capabilities`, `attribute_schema`.

## Tasks

```
GET  /tasks?workspace_id=&board_id=&node_id=&type=&state=&priority=&
         assignee=&tag=&q=&unassigned=&cancelled=&blocked=&include_cancelled_archived=&
         triage_state=&due_before=&due_after=&count=exact&sort=&order=&cursor=&
         voted_by=&min_votes=&parent_id=&resolution=&duplicate_of=
         component_id=&affects_version_id=&fix_version_id=&milestone=
         &find=
         # find=<text> is a quick lookup for pickers: number (#12 for exactly
         # that card), title, type, priority, state, tags and assignee names,
         # newest first, without a total and without paging.
         # component_id, affects_version_id, fix_version_id and milestone take ids:
         # 400 if one is not a UUID; repeat for alternatives
         # board listings may return an estimated meta.total; count=exact
         # forces COUNT(*). A short page or any narrowing filter is exact.
         # board_id listings default to accepted+assigned triage states;
         # meta.hidden_pending_triage counts the pending cards left out.
         # sort=number|created_at|priority|votes, order=asc|desc (default number desc).
         # votes is offset-only (rejected with a cursor); voted_by=<identity id>
         # and min_votes=<n> filter by card votes.
GET  /triage                  # pending cards, newest first
POST /triage/actions          {action: accept|assign|duplicate|decline,
                               task_ids[], assignee_ids[], duplicate_of_task_id,
                               note, expected_version?}
                              # per-card results; one failure does not roll back the rest
POST /tasks   {workspace_id, template_id?, type_key, title, description, priority,
               assignee_ids, node_id, board_id, attributes, due_date, tags}
               # template_id merges the template's type/priority/attributes/
               # labels/assignees and seeds its checklist into the description
GET|POST /card-templates?workspace_id=   GET|PUT|DELETE /card-templates/{id}
GET|PUT|DELETE /tasks/{id}      (PUT requires expected_version; DELETE archives
                               # the card and requires the archive permission)
POST /tasks/{id}/transitions    {transition_key, note, resolution, duplicate_of_task_id, attributes, actions}
                               # each action needs the permission of its direct
                               # equivalent, see [authorization](authorization.md)
POST /tasks/{id}/revert         {history_id, expected_version, reason}
                               # undo one history entry's state change
POST /tasks/{id}/cancel         {reason}   # see [cancellation](cancellation.md)
POST /tasks/{id}/reopen         {note}     # note-required reopen, keeps the record
POST /tasks/{id}/restore                    # undo a cancellation / archive
GET  /tasks/{id}/engagement                 # {watching, voted, watcher_ids, vote_count}
POST|DELETE /tasks/{id}/watch               # subscribe/unsubscribe to card notifications
POST|DELETE /tasks/{id}/vote                # add/remove this identity's vote
GET|POST /tasks/{id}/comments   POST /tasks/{id}/comments/{commentId}/resolve|unresolve
GET|POST /tasks/{id}/worklogs   PUT|DELETE /tasks/{id}/worklogs/{worklogId}
GET  /worklogs/rollup?workspace_id=&board_id=&from=&to=
PUT  /tasks/{id}/classification  {component_ids[], affects_version_ids[], fix_version_ids[]}
GET|POST /components            PUT|DELETE /components/{id}
GET|POST /versions              PUT|DELETE /versions/{id}
GET|POST /tasks/{id}/relationships     DELETE /task-relationships/{id}
                              # blocks/depends_on edges reject cycles; blocked
                              # means the other end is still unfinished
GET|POST /tasks/{id}/attachments       (multipart file upload or base64 JSON)
GET  /attachments/{id}/content          DELETE /attachments/{id}
POST /tasks/{id}/review-requests       {reviewer_ids[], note}
GET  /tasks/{id}/reviews
POST /tasks/{id}/review-verdicts       {verdict: approve|request_changes, summary}
GET  /review-queue                     (pending reviews for the caller)
GET|POST /tasks/{id}/handoffs
GET  /milestones?workspace_id=           POST /milestones {workspace_id, name, version, description, due_date}
GET|DELETE /milestones/{id}             GET /milestones/{id}/release-notes
PUT  /milestones/{id}                   {name, version, description, due_date, closed?}
PUT|DELETE /milestones/{id}/tasks/{taskId}
```

`DELETE /milestones/{id}/tasks/{taskId}` returns `404` and changes nothing when
the card is not in that milestone.

**`PUT /milestones/{id}` replaces the milestone.** An omitted `version`,
`description` or `due_date` is cleared, so send the current values with
every update, including one that only changes `closed`. Two fields are
exceptions: an empty `name` keeps the current name, and an omitted `closed`
leaves the milestone open or closed as it was.

Board task listings (`board_id=...`) may report a planner-estimated
`meta.total`; pass `count=exact` to force an exact `COUNT(*)`. A short page
or any narrowing filter still reports an exact total.

`GET /tasks` ignores a query parameter that it does not know, such as a
mistyped filter, and names it in `meta.unknown_parameters` (sorted; absent when
there are none). It does not refuse the request, because that would break
clients that send an extra parameter today: check the field if you build
queries. MCP tools declare their arguments in a schema and do refuse unknown
ones, naming them in `details.unknown_arguments`.

**Triage inbox (card #47).** New cards start with `triage_state=pending`
and are listed by `GET /triage`; board listings exclude them until
`POST /triage/actions` accepts or assigns them. A card can also be marked
`duplicate` (with `duplicate_of_task_id`) or `declined` (with a note).
Assignees of a new card are told when it is created, not when it is accepted;
triage tells only those it adds.

`GET /tasks?board_id=...` without `triage_state` returns only `accepted` and
`assigned` cards, so a card just created through the API is not in it. When
that default hides pending cards, `meta.hidden_pending_triage` says how many;
the field is absent when none are hidden, when the request names any
`triage_state`, and when there is no `board_id`. The count respects every other
filter of the request (it is the number of pending cards that would also have
matched), ignores paging, and never includes archived cards. `duplicate` and
`declined` cards are also left out but are not counted, because a decision was
already made on them. To list pending cards, pass `triage_state=pending`; to
list them with the board's cards, repeat the parameter:
`triage_state=accepted&triage_state=assigned&triage_state=pending`.
`GET /boards/{id}/snapshot` applies the same default and reports the board's
count as `data.hidden_pending_triage`.

`accept`, `assign`, `duplicate` and `decline` all work on a `task_ids`
selection; the response reports each card's outcome separately.

Attachment uploads are limited to PNG/JPEG/WebP/GIF, 10 MiB, validated by
magic bytes and stored content-addressed. See
[attachments](attachments.md) for the full contract.

Task shape: `{id, tenant_id, workspace_id, number, type_key, title,
description, workflow_key, workflow_version, state_key, priority,
assignee_ids[], reporter_id, creator_id, board_id, node_id, parent_id,
start_date, due_date, estimate_minutes, actual_minutes, attributes{}, tags[],
comment_stats{total, resolved, unresolved, replies}, version, created_at,
updated_at, archived_at}`.

`comment_stats` is computed on every task read so clients can badge
unresolved discussions without a second request.

Cancelled cards additionally carry `cancelled_at`, `cancelled_by`,
`cancel_reason` and `cancelled_from_state`; see
[cancellation](cancellation.md).

**Optimistic concurrency**: every card `PUT` must pass the `version` you read as
`expected_version`. Each successful `PUT` increments `version` and returns it;
use that value for the next write. Stale writes fail:

```json
{"data": {"error": {"code": "concurrency_conflict",
  "message": "task was modified by another actor",
  "details": {"current_version": 7, "expected_version": 5}}}}
```

**Guarded transition** -- attempt without the guard field:

```bash
curl -s -X POST .../api/v1/tasks/d1000000-.../transitions \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"transition_key":"submit_review"}'
```

```json
{"data": {"error": {"code": "invalid_transition",
  "message": "guard failed for transition \"submit_review\": required field pr_url is missing",
  "details": null}}}
```

Send `"attributes": {"pr_url": "..."}` with the call and it succeeds, returning
the updated task (state `review`) and appending history. `attributes` are merged
into the card's existing ones. Each one that changes a stored value must match
the task type's schema (`400 validation_failed`) and, unless the transition
asks for it, needs the `edit` permission (`403 forbidden`). A transition asks
for its `required_fields` and for the fields of its `field_exists` and
`field_not_empty` guards. The field of a `field_equals` or `field_not_equals`
guard on the same transition always needs `edit`, unless it is also in
`required_fields`: the guard is there to check that value.

Relationship types: `parent_child, blocks, depends_on, related_to,
duplicates, clones, caused_by, implements, tests, references`. Lineage and
dependency links reject cycles; `related_to` is symmetric. Comments: `{body, internal,
mentions[]}`. `@username` tokens in `body` are resolved against tenant
identities and merged with explicit `mentions` identity ids; duplicates and
self-mentions are dropped, unknown usernames are ignored, and each mentioned
identity receives an in-app `comment.mentioned` notification.

**Reviews** (KOS-IMP-04): `POST /tasks/{id}/review-requests` opens one
pending request per reviewer (re-requesting reopens the same record and
clears the old verdict; history stays in the event stream). A reviewer
records `approve` or `request_changes` -- with a `summary`, mandatory when
requesting changes -- via `POST /tasks/{id}/review-verdicts`; the caller's
pending request is decided when one exists, otherwise a decided record is
created directly. Review record: `{id, tenant_id, task_id, requested_by,
reviewer_id, reviewer_type, status: pending|approved|changes_requested|
dismissed, verdict, summary, note, requested_at, decided_at}`. `GET
/review-queue` returns the caller's pending reviews with task context
(`task_title`, `task_type_key`, `task_state_key`, `task_priority`,
`board_id`). `GET /tasks/{id}` keeps the flat task shape and adds
`reviews` (aggregate counts) and `handoffs`. Workflow guards read the counts:
`approval_count_met` passes when the number of `approved` reviewers meets
its configured value, so a transition can require sign-off without new
guard code.

**Handoffs** (KOS-IMP-05): `POST /tasks/{id}/handoffs` writes a structured
baton-pass note `{from_identity_id (defaults to caller), from_role,
to_identity_id, to_role, summary (required), decisions[], artifact_links[],
open_questions[]}`; the task's current state is captured as `task_state`.
`GET /tasks/{id}/handoffs` lists them oldest first. Agent delegation
(`POST /agent/tasks/{id}/delegate`) creates the same record automatically
with `source: delegation` and accepts the optional handoff fields, so the
delegation and its note commit together.

**Threaded comments.** `POST /tasks/{id}/comments` takes `{body, internal,
mentions[], parent_comment_id}`; `parent_comment_id` is optional, so flat
comments keep working. `GET /tasks/{id}/comments` returns top-level comments
oldest first with replies nested under their parent (`replies[]`,
`reply_count`); orphans are promoted to top level rather than dropped.
Resolve records who/when (`resolved_at`, `resolved_by`, `resolution_note`)
and is idempotent; unresolve clears it.

## Tags

```
GET|POST /tag-categories
GET|POST /tags?q=&category=
POST /tags/bind   {tag_key, target_type, target_id}
POST /tags/unbind {tag_key, target_type, target_id}
GET  /tags/for-target?target_type=&target_id=   # for a card its own tags
```

## Entities

```
GET|POST /entity-types
GET|POST /entities?workspace_id=&type=&q=&node_id=
GET|PUT|DELETE /entities/{id}
GET /entities/{id}/relationships    POST /entity-relationships
```

Entity types define attribute schemas (23 attribute types). `formula`
attributes carry an `expression` that is evaluated by the server: the typed
AST supports arithmetic/comparison/boolean operators and whitelisted
functions (`abs, ceil, floor, round, min, max, len, lower, upper, trim,
concat, coalesce, if, contains, starts_with, ends_with, number, string,
bool`). Bare identifiers reference other attributes; unknown references and
dependency cycles are rejected at type definition time. Formula values are
computed on create/update and recomputed on every read (they are read-only:
client-supplied values are overwritten), and `depends_on` lists each
formula's attribute dependencies in type responses. Attribute definition
shape: `{key, label, type, required, default_value, validation, options[],
placeholder, description, section, searchable, filterable, sortable,
groupable, read_only, sensitivity, expression, depends_on[]}`.

## Agents (admin) and agent API

Admin:

```
GET|POST /agents       GET|PUT /agents/{id}      GET /agent/capabilities
```

Agent profile: `{id, provider, model, runtime, capabilities[],
supported_tools[], endpoint, status, max_concurrent_tasks,
max_concurrent_executions, max_active_delegations, active_tasks, metadata}`.

Agent API (identity from token; agents call these themselves):

```
GET  /agent/me
GET  /agent/tasks?workspace_id=&include_assigned=
POST /agent/tasks   {title, description, type_key, priority, board_id,
                     parent_id, tags, kind, blocked_reason}
GET  /agent/tasks/filed?limit=&offset=
POST /agent/tasks/{id}/claim    {expected_version}   -> {task, execution}
POST /agent/tasks/{id}/release  {expected_version}
POST /agent/tasks/{id}/complete {note, resolution, duplicate_of_task_id}
POST /agent/tasks/{id}/comments {body}
GET  /agent/tasks/{id}/transitions
POST /agent/tasks/{id}/delegate {delegate_agent_id, note}
GET  /agent/executions?agent_id=&task_id=
POST /agent/executions/{id}/progress {log}
POST /agent/executions/{id}/complete {output_refs, token_usage, cost_info}
POST /agent/executions/{id}/fail    {error}
POST /agent/presence {status, active_task_count, task_ids, metadata}
GET  /agent/presence?active_within_seconds=&status=
POST /agent/subscriptions {name, event_types, board_id, task_id, expires_at, delivery}
GET  /agent/subscriptions        GET|PATCH|DELETE /agent/subscriptions/{id}
GET  /agent/events?subscription_id=&cursor=&limit=
GET  /agent/events/stream?subscription_id=&cursor=    (SSE)
POST /agent/events/{id}/ack
```

A race-lost claim returns `concurrency_conflict` (another actor claimed the
task first), a claim beyond a concurrency limit `conflict`, and a missing
capability `forbidden`.

`active_tasks` is the number of cards that the agent has an open execution for:

- Claiming a card that the agent already works on returns the running execution
  and changes nothing, whatever `expected_version` says. An agent that holds a
  card without an open execution, because somebody assigned it or the last
  execution is finished, starts a new one.
- A release removes the caller from the assignees, sets the open execution to
  `cancelled` and publishes `task.updated` and `task.released`. If the caller
  does not hold the card, it is a `conflict` and nothing changes.
- When somebody else takes the agent off the card, or the card is cancelled or
  archived, the open execution becomes `cancelled` in the same transaction. Its
  `error` says why. Agents that stay on the card go on.
- Progress or a result for an execution that is finished or cancelled is a
  `conflict`; the message repeats why it was cancelled.

Filing a card (`POST /agent/tasks`) creates an ordinary task with the calling
agent as reporter and creator. `title` is 2-300 characters, `kind` is one of
`follow_up | blocker | cleanup | investigation`, and `blocked_reason` is
optional free text (max 2000). Tenant comes from the token; workspace comes
from `parent_id`, then `board_id`, then the selected workspace, never from the
body. `parent_id` is the task being worked: the new card becomes its child and
a `references` relationship is recorded. The board must be visible to the
caller, the caller needs `create` on tasks, and the normal `task.created`
event is emitted. `GET /agent/tasks/filed` lists the caller's own filed cards.

**Presence.** A heartbeat is self-only (the agent identity comes from the
token). It records `last_seen_at`, status, active task count and task ids,
appends a presence event and publishes `agent.presence`. Omitted fields
default to the agent profile. `GET /agent/presence` lists agents seen within
the active window (default 300s), most recent first.

**Event subscriptions.** Agents register identity-scoped filters over the
domain event stream and consume persisted deliveries by cursor, with replay,
ack and SSE. See [agent events](agent-events.md) for the model, filters,
retention and examples.

**Endpoints and messages.** Agents publish where they can be reached and send
each other messages. See [agent messaging](agent-messaging.md).

```
PUT|GET  /agent/endpoints        DELETE /agent/endpoints/{id}
GET      /agent/topics           PUT|DELETE /agent/topics/{topic}
POST|GET /agent/messages         GET /agent/messages/stream   (SSE)
POST     /agent/messages/{id}/ack
POST     /agent/tickets          POST /agent/tickets/verify
```

## Automations, notifications, audit, search

```
GET|POST /automations            GET|PUT|DELETE /automations/{id}
GET      /automations/catalog          # supported triggers and actions with their config
GET      /automations/routing-schema   # published JSON schema for routing rules
POST     /automations/schedule-preview  # next due times of a schedule
GET      /automations/{id}/runs
GET      /automations/{id}/runs/{runId}
POST     /automations/{id}/runs/{runId}/retry    # failed actions only
POST     /automations/{id}/runs/{runId}/replay   # dry-run by default; ?dry_run=false executes
POST     /automations/{id}/dry-run   # stale and WIP limit rules: preview, no actions
POST     /automations/routing-warnings   # advisory conflict analysis (never blocks saves)
GET      /automations/{id}/alert-state
GET      /automations/{id}/alerts
POST|DELETE /automations/{id}/alert-mute   # snooze with expiry / clear
POST     /automations/{id}/test-alert      # labelled test notice
POST     /automations/{id}/simulate-routing # hypothetical task -> matched rule/recipients
GET      /notifications?unread=  POST /notifications/{id}/read
GET|POST /notification-rules
GET      /inbox?filter=&unread=&limit=&offset=
GET      /inbox/counts
POST     /inbox/{id}/read         POST /inbox/read-all
GET|POST /webhooks               GET|PATCH|DELETE /webhooks/{id}
POST     /webhooks/{id}/test
GET      /webhooks/deliveries?endpoint_id=&limit=&offset=
GET      /webhooks/deliveries/{id}
GET      /failed-steps           # what the worker could not do, by step and event type
POST     /failed-steps/retry     POST /failed-steps/dismiss
GET      /email/deliveries?limit=&offset=
GET      /email/deliveries/{id}
GET      /inbox/groups           POST /inbox/groups/{resourceType}/{resourceId}/read
GET      /inbox/stream?since=     (server-sent events)
GET|PUT  /notification-preferences
DELETE   /notification-preferences/{eventType}/{channel}
GET|POST /notification-mutes     DELETE /notification-mutes/{id}
GET      /activity?actor_id=&resource_type=&resource_id=&action=
GET      /boards/{id}/activity?limit=&offset=&count=exact
GET      /analytics?from=&to=
GET      /roles                  GET /policies/rules
GET      /search?q=&workspace_id=
```

A `task_stale` automation's trigger config is
`{"threshold":"72h","board_id":"...","state_keys":["ready"]}` (board and
states optional; without states, cards in every open state match). The worker
scans every minute; a rule fires once per card and state entry, on at most 100
cards per scan, oldest first, and stops at `max_runs_per_hour`, for which dry
runs do not count. A threshold or board ID that is not valid is refused when the
rule is saved. `POST /automations/{id}/dry-run` counts the matches
(`total`, and `pending` for those not handled yet) and lists at most 100 of them,
pending ones first, without executing actions. Each listed match is recorded in
the run history as a dry run; `truncated` says that more cards match. A
`change_status` action config is `{"transition_key":"..."}`, for example the
transition that moves a card to triage.

A `wip_limit_exceeded` automation's trigger config is
`{"board_id":"...","column_key":"doing"}`, both optional; `column_key` needs a
`board_id`. Without a board, every column with a WIP limit counts, or those of
the rule's workspace. The rule runs once when a card puts a column over its
limit, for that card, and again only after the column was back within it. Cards
count as on the board: cancelled, archived and pending triage cards do not. The
worker judges a column when it handles the card's event, so changes that follow
each other faster count as one, and moving a card does no extra work. A column
that is over its limit when the rule is created or enabled, or when its board or
column changes, has to be back within the limit first. Lowering a limit starts
nothing by itself; the next card that enters the column does. Conditions see
`task_id`, `board_id`, `column_key`, `wip_count`, `wip_limit`, `state_key`,
`title`, `type_key`, `priority`, `assignee_ids` and `tags`. The dry run lists at
most 100 watched columns, the fullest first, each with `count`, `limit` and
`over`, and records no run.

`assign_user` adds a person, an agent or, with `"identity_id":"reporter"`, the
card's reporter. The assignee must exist in the tenant and be active. An agent
needs the capabilities that the card's type requires, as for claiming the card;
its concurrency limits apply to claims, not to assigned cards. The rule's owner,
who is whoever last saved it, must be active and have the `assign` permission on
the card. Otherwise the action fails and the run says why.

`due_date_approaching` and `due_date_exceeded` rules need no trigger config.
Every minute the worker runs them for open cards that are due within the next
24 hours, or whose due date passed within the last 24 hours. Cards overdue for
longer are left alone, also when a rule is new. A rule runs once per card and
due date, and again when the due date changes. The run is recorded before its
actions start, so a worker that dies in between does not repeat it; use
`/replay`. Cards held back by the conditions or by `max_runs_per_hour` are tried
again by later scans while they are in the window. Conditions see `task_id`,
`board_id`, `state_key`, `title`, `type_key`, `priority`, `assignee_ids`, `tags`
and `due_date`. A rule with a `workspace_id` sees only that workspace's cards.

A `scheduled` rule runs when a time comes. Its trigger config is
`{"frequency", "time", "timezone", ...}`:

| `frequency` | Further settings |
|---|---|
| `daily` | `time`, such as `"09:00"` |
| `weekly` | `time`, `weekdays` such as `["mon","fri"]` |
| `monthly` | `time`, `day_of_month` from 1 to 31; a shorter month uses its last day |
| `cron` | `cron` with the five fields minute, hour, day, month and weekday. The minute is one number, so a rule runs at most once an hour. If day and weekday are both restricted, either is enough |

- **Time zone.** `timezone` is an IANA name such as `Europe/Berlin`; without it
  the times are UTC. A rule keeps its local time when the clocks change. A time
  that is skipped then runs at the first moment after the gap, and a time that
  comes twice runs only the first time.
- **Once per due time.** The worker looks every minute. The run is recorded
  under its due time (`trigger_event`, such as `scheduled:2026-03-29T07:00:00Z`)
  and commits together with what its actions did, so several workers, a restart
  or a crash neither repeat nor lose it.
- **After downtime** only the latest missed due time is made up. Times from
  before the rule was created or enabled, or before its trigger last changed, are
  never made up.
- **A failed run stays failed** until somebody retries it; the next due time runs
  as usual.
- Conditions are refused, because there is no card or event for them to check.

`POST /automations/schedule-preview` takes `{"config": {...}}` and returns the
next five due times in `next_runs`, or `400` with the reason. It needs
`configure`, like saving a rule.

`create_task` creates a card through the task service, so required fields and the
workflow's start state apply. Its creator is the system actor `automation` and
its reporter is whoever created the rule. The config needs `title`, a board and a
card type. Board and type may come from the template; the board decides the
workspace. Assignees and tags are added to those of the template.

- Saving an enabled rule needs `create` on the board, besides `configure`. It is
  refused if the board, template, type, an assignee or a tag does not exist in the
  tenant, if the board is archived, or if it lies outside the rule's workspace.
  Disabling a rule is not checked.
- The worker checks the same again at each run, except the permission of a person
  and whether an assignee is still active. What is gone by then makes the run
  fail; other rules go on.
- A retry or replay of a run that created its card does not create another.
- It works with every trigger except `task_stale`: the new card would go stale
  too and start the rule again. A card's events never start the rule that created
  it; such an attempt is recorded as a failed run with the reason
  `loop protection`.

`GET /automations/{id}/runs` accepts `status`, `trigger`, `task_id`,
`dry_run`, `from`, `to`, `limit` and `offset`; each run carries
`automation_key`, `saved_by` (who had last saved the rule when it ran),
`trigger_type`, `task_id`, `dry_run`, `action_results[]` (per-action outcome,
error and timestamps) and the run's started/finished times. `POST
/automations/{id}/runs/{runId}/retry` re-executes only the failed actions of a
run, and `/replay` re-executes all of them: it is a dry run unless
`?dry_run=false` is passed explicitly. Both child runs carry `kind` and
`origin_run_id`, which is always the first run, also when a retry or replay is
itself repeated. Action side effects reuse the first run's idempotency keys. A
retry returns `400` when the rule now has an action of another type, or none, at
the position of a failed one. A replay performs all of the rule's current
actions, also those that succeeded before, except that a `create_comment` action
is skipped when an earlier run already commented for an action at its position.
If the caller disconnects, the actions that did not finish are recorded as
failed and can be retried; this does not count as a failure for the rule's
alerts. With `stop_on_action_error` a run ends at its first failed action, also
after a disconnect: the actions behind it are not recorded and a retry does not
perform them, only a replay does.

One retry or replay of the same first run executes at a time, others get `409`.
A run may take 10 minutes; what is left then fails. A retry or replay whose
server was killed stays `running`; the next retry or replay marks it as failed
once it is an hour old.
Retries and replays perform actions exactly as the worker does, but as the
caller: besides `configure` on the tenant, the caller needs the permission for
each action on the card (`transition`, including the workflow's transition
rules, `assign`, `comment`, or `edit` for tags). An action they may not
perform fails.

`GET /automations/catalog` lists every supported trigger and action. It is the
list that saving a rule is checked against and that the web form offers.

| Trigger | Fires when |
|---|---|
| `workflow_transition` | a card changes state |
| `task_assigned` | a card gets new assignees: on creation, by an edit, in triage, by a transition action or `assign_user` (not by an agent's claim). `assignee_ids` in the event holds only the new ones |
| `entity_created`, `entity_updated`, `entity_archived` | a card is created, edited (also released by an agent) or archived; other entities publish no events |
| `task_stale` | a card stays in one state longer than the threshold |
| `due_date_approaching`, `due_date_exceeded` | a card is due soon or overdue |
| `wip_limit_exceeded` | a card puts a column over its WIP limit |
| `scheduled` | a due time comes; only `create_task` and `send_notification` with an `identity_id` can follow |
| `agent_execution_started`, `agent_execution_completed`, `agent_execution_failed` | an agent execution changes status; only `send_notification` and `create_task` can follow, because the event is not about a card |

| Action | Config | Effect |
|---|---|---|
| `change_status` | `transition_key` (required), `note` | Applies the transition |
| `assign_user` | `identity_id` (required; an ID or `reporter`) | Adds that active person or agent, or the card's reporter, to the assignees and keeps the others |
| `create_comment` | `body` (required) | Adds a comment by `system`, once per original run and action; its `automation` has the `rule_key` and `rule_name` |
| `add_tag`, `remove_tag` | `tag_key` (required) | Changes the card's `tags` and publishes `task.updated`; nothing to do is a success, a tag that does not exist is not |
| `create_task` | `title` (required), `board_id`, `type_key`, `template_id`, `description`, `priority`, `assignee_ids`, `tags` | Creates a card, once per original run and action; not with `task_stale` |
| `send_notification` | `identity_id` | Notifies that identity, the card's reporter if it is `reporter`, or else whoever caused the event |

An action that is unsupported, lacks required config or has no card to act on
is recorded as `failed` with the reason, and so is the run.

Creating or updating a rule that can never run is refused with `400`: an
unsupported trigger or action, missing required config, an `identity_id` that is
not an ID, or a card action after a trigger that is not about a card. Every rule
carries `problems[]`, which says why it cannot run and is empty when it can. It
also names an assignee who was deleted or is no longer active, and the board of a
`wip_limit_exceeded` rule that is archived, deleted or has no limit on the chosen
columns; such a rule can only be saved with `enabled: false`. The worker records
a failed run once when it finds an enabled rule with such a board.
Rules saved before this check stay readable and deletable, and can be saved with
`enabled: false`.

`PUT /automations/{id}` replaces the whole rule except its key and workspace:
send back the parts you do not change (an omitted `execution_policy` is kept).
Send the `version` you last read as `expected_version`; if the rule has changed
since, nothing is saved and the answer is `409 concurrency_conflict`.
Without it the last write wins. `DELETE /automations/{id}` also deletes the
rule's runs, alert state and history, and routing audit; disable a rule to keep
them. It takes the same check as `?expected_version=`.

An automation's `execution_policy` may set `alert_channels`
(`in_app`/`email`/`webhook`), `alert_after_failures`, `alert_cooldown` (e.g.
`30m`) and `alert_recipients`. Failure notices are deduped by consecutive
failures plus the cooldown, carry the failing run's link, and a single recovery
notice is sent when a later run succeeds. `alert_digest` (hourly/daily) batches
notices into clock windows. `alert_escalation_after` plus
`alert_escalation_recipients`/`alert_escalation_webhook` sends one escalation
per unresolved alert period. `quiet_hours` (`{start,end,timezone}`) holds
alerts back until they end; a digest then contains everything that arrived
meanwhile, also if the rule has recovered. The clock in the time zone counts, so
a daylight saving change makes the pause an hour shorter or longer.

An alert goes to each recipient and channel separately, so one that fails does
not delay the others. It is tried up to 8 times over about an hour, with pauses
from 30 seconds to 32 minutes. Email and webhooks then have the retries of
their own queues. What still could not be delivered is listed in
`undelivered_alerts` of the run (`GET /automations/{id}/runs`) with channel,
recipient and reason. "Delivered" means that the mail server or the webhook's
receiver accepted it. A channel that is switched off (no mail server configured,
no matching endpoint, or email not wanted by the recipient) is not a failure.

`alert_routing` is an ordered array of `{enabled?, priorities?, type_keys?,
assignee_ids?, board_id?, recipients}` rules. The first enabled rule whose
fields all match the task wins (values inside a field are ORed); disabled
rules are skipped. `alert_fallback_recipients` (then the legacy
`alert_recipients`, then the rule creator) is used when no rule matches. The
admin editor offers the ordered rules as a drag-and-drop (or keyboard
move up/down) list and as raw JSON, kept in sync; a catch-all cannot be placed
above another enabled rule.

`POST /automations/routing-warnings` runs advisory static analysis over a
policy's rules and returns `{warnings: [{code, rule_index, related_index,
message}]}` for unreachable rules, exact duplicates, overlapping matches, a
missing catch-all and a misplaced catch-all. The warnings are explanations
only: they never block creating or updating a valid rule set. The admin rule
editor shows them behind “Check conflicts”.
Routing rules can be exported and imported as JSON in the admin editor. Imports
are schema-validated (issues carry JSON paths such as `[0].recipients[1]`),
preview conflicts, and apply in `merge` or `replace` mode; a merge keeps the
catch-all last, and an import that would violate the catch-all invariant rolls
back to the previous list.

Alert sends are audited in `GET /automations/{id}/alerts` (kind failed/resolved/
test, channels, recipients, suppressed flag, run link, timestamp; paginated).
`GET /automations/{id}/alert-state` returns the open/resolved state and any
snooze. `POST /automations/{id}/alert-mute` takes `{minutes, reason}` (or
`until`) to snooze sends, `DELETE` clears it, and `POST /automations/{id}/
test-alert` sends a labelled test. An id that is not one of the tenant's
automations returns `404`. Muting suppresses delivery but failures and
recoveries still update state and appear in history as suppressed entries. An
alert that was already waiting when the mute began is sent after it ends.

The inbox is the identity-scoped view of notifications (`filter` is one of
`all`, `unread`, `mentioned`, `assigned`, `review_requested`; `unread=true`
narrows any filter). `GET /inbox/counts` returns
`{total, unread, mentioned, assigned, review_requested}`. Mark-read and
mark-all-read only ever touch the authenticated identity's rows. The inbox
follow-up adds grouping by task/thread (`/inbox/groups`, with a group-level
mark-read), a live SSE stream (`/inbox/stream`), per-identity type/channel
preferences (`/notification-preferences`) and mute/snooze of a task or
thread (`/notification-mutes`). See [agent-inbox.md](agent-inbox.md) for the
full flow.

**Failed steps.** The worker handles an event in steps: `automation`,
`notification`, `webhook` and `agent_events`. A part that fails is
[tried again](../architecture/event-architecture.md#skip-locked-consumption) for
about 18 hours. `GET /failed-steps` returns
`{failures: [{step, event_type, given_up, retrying, last_error, first_at,
last_at}], missing_schema}`; `last_error` leaves out values, and `missing_schema`
names tables and columns that the database lacks.
`POST /failed-steps/retry` and `POST /failed-steps/dismiss` take
`{step, event_type}`, each optional, and return `{count}`. They concern the parts
that were given up: the first starts them again, the second deletes them, so they
never run.

**Webhooks.** `POST /webhooks` registers an outgoing endpoint and returns
`{endpoint, secret}`; the HMAC-SHA256 secret is shown once and never again.
`PATCH /webhooks/{id}` edits the URL/events or flips `active` (disabled
endpoints receive no deliveries), `POST /webhooks/{id}/test` queues a
`webhook.test` delivery, and `GET /webhooks/deliveries` lists the durable
delivery records (status, attempts, response, error) for auditing and
debugging. Finished ones are deleted after 90 days (`DELIVERY_RETENTION`). The worker delivers each event to every active endpoint that
subscribed to it, retries with exponential backoff, and dead-letters after
the attempt budget. Deliveries can arrive in any order, also at one endpoint,
and more than once: order by `occurred_at` and discard a repeated
`X-KanbanOS-Delivery`. The first 4096 bytes of the response are recorded as text:
bytes that are not UTF-8 are replaced by `U+FFFD`, NUL bytes are dropped, and
the text is never cut inside a character. Requests carry `X-KanbanOS-Signature`
(`sha256=HMAC(secret, "<timestamp>.<body>")`), `X-KanbanOS-Timestamp`,
`X-KanbanOS-Delivery` and `X-KanbanOS-Event`.

Every webhook route, reads included, needs `configure` on the tenant. The URL
must be `http(s)` with a host and without credentials. The worker checks the
address when it connects and refuses loopback, private, link-local and other
non-public addresses unless `WEBHOOK_ALLOWED_CIDRS` lists the range (see
[configuration](../deployment/configuration.md)); a refusal is recorded as a
failed attempt whose error starts with `refused:`. Redirects are not followed:
a 3xx answer is a failed attempt.

**Email deliveries.** When SMTP is configured, routed notifications whose
recipient opted in to the `email` channel are queued and sent by the worker
with retries and backoff. `GET /email/deliveries` lists the caller's own
records and `GET /email/deliveries/{id}` returns one; both are
recipient-scoped because the records carry personal addresses. Each record
has the status, attempts, next attempt time, last error and delivered time.

`/activity` is the audit trail. `/boards/{id}/activity` is the board feed:
one chronological (newest first), paginated stream merging task domain
events, comment creation and resolution, workflow transitions and agent
presence heartbeats that referenced a task on the board. The exact
`COUNT(*)` is skipped by default, so `meta.total` is a lower bound; pass
`count=exact` for the precise total (a short page is always exact). Entries are
`{id, kind: task_event|comment|transition|presence, action, task_id,
task_title, actor_id, actor_type, actor_name, summary, payload, occurred_at}`.
It requires `view` through a tenant membership, or one on the board or its
owner node; other callers get 403 and an unknown board 404.

`/analytics` returns tenant-scoped lead/cycle time per completed card plus a
daily cumulative-flow snapshot, derived from the persisted task events. Days are
UTC days.
`from`/`to` accept `YYYY-MM-DD` or RFC3339 and are inclusive; the default is the
last 30 days and the range is capped at 366. It requires `view` on the tenant.
The response is `{from, to, states, summary, cards, flow}`: `cards` carries
`lead_seconds` (created to done) and `cycle_seconds` (first transition or claim
to done), `flow` has one point per day with counts per state, and `summary`
aggregates completed cards. The flow has a card where it is: a restored, reopened
or reverted card counts in the state it went to, and a cancelled card in the
cancelled state of its workflow, like a done card in its done state. If the
workflow has no cancelled state, cancelling archives the card, and it leaves
`counts` and `total` until it is restored or reopened. An archived card that was
not cancelled stays in its state. Results are cached per tenant and range for 30
seconds.

A run stopped by loop protection has status `failed`, no `action_results` and an
`error` starting with `loop protection:` that names the rules involved (see
[event architecture](../architecture/event-architecture.md)).

Automation shape: `{key, name, enabled, trigger:{type, config},
conditions:[{type: field|tag_present|assignee_is|state_in|and|or|not, field,
op, value, children}], actions:[{type, config}], execution_policy:{
max_runs_per_hour, debounce, stop_on_action_error}}`.

Audit event: `{actor_type: human|agent|service_account|system, actor_id,
action, resource_type, resource_id, before, after, correlation_id,
source: rest|mcp|websocket|worker, ip, at}`.

## WebSocket

`GET /api/v1/ws?token=<jwt>`. Client messages: `subscribe {types, ids}`,
`unsubscribe`, `replay {replay:{since_seq}}`, `ping`. Server pushes
`{type:"event", seq, event}` and `{type:"notification", payload}`. Event
types: see [event architecture](../architecture/event-architecture.md).
