# Event Architecture

KanbanOS uses a **transactional outbox** as its event backbone. Domain
events are written in the same transaction as the state change that caused
them, then consumed by the worker (automations, notifications) and streamed
to humans via the WebSocket hub with replay. There is no external broker.

Code: `internal/infrastructure/postgres/store.go` (outbox), `domain/event`
(vocabulary), `internal/transport/websocket/hub.go`.

## Outbox

- Table `domain_events`: `seq` (bigserial), `tenant_id`, `type`,
  `aggregate_type`, `aggregate_id`, `actor_type`, `actor_id`, `payload`
  (jsonb), `published_at` (null until consumed), `created_at`.
- `OutboxPublisher.Publish` is called **inside** `InTx` blocks (e.g. task
  transition publishes `task.transitioned` atomically with the state write).
  Consumers never miss an event and never see one without its state change.
- An insert of `task.created`, `.transitioned`, `.claimed`, `.completed`,
  `.cancelled`, `.restored`, `.reopened` or `.reverted` also updates the figures behind `/analytics`, by a trigger in the
  same transaction (see [database](../development/database.md)).
- `seq` is global (one database) but every query is tenant-scoped; the
  websocket replay uses per-tenant sequence ordering.

## SKIP LOCKED consumption

```sql
SELECT ... FROM domain_events e
WHERE published_at IS NULL
  AND NOT EXISTS (/* an earlier unpublished event of the same aggregate */)
ORDER BY seq
LIMIT 1
FOR UPDATE SKIP LOCKED
```

`Store.ConsumeNext(ctx, skip, handler)` handles one event in one transaction:

1. Claim and lock the oldest free event with `SKIP LOCKED` (safe for N
   concurrent workers). Only the oldest unpublished event of an aggregate can be
   claimed, so one card's events are handled in order, and no worker waits for
   another: a busy card is passed over.
2. Run the handler: automations, notifications, webhook queueing and agent
   event subscriptions. They write through the handler's context, which carries
   the transaction.
3. Mark the event published and commit.

The worker does this for up to 50 events before periodic jobs get a turn.

**Exactly once in the database.** What handling an event writes and the mark
that it is published commit together. This covers automation runs and their
actions, notifications, queued webhook and email deliveries, agent event
deliveries, and events published by automations. A worker that is stopped or
killed leaves nothing of the event it was handling, and earlier events stay
done.

**At least once outside it.** Sending a queued webhook or email and pushing to
an agent socket happen later and can be repeated; the delivery id stays the
same. See [Webhook and email delivery](#webhook-and-email-delivery) and
[agent events](../api/agent-events.md). The one-minute scans (stale cards,
digests) are not events and do not use this transaction.

**Failures.** The handler runs four steps (`cmd/worker/steps.go`), and each
consists of parts that fail one by one: one automation rule, one recipient of a
notification, the webhook queue, the agent subscriptions. A part that fails is
undone, stored in `event_step_failures` in the same transaction, and tried again
on its own; the rest of the event is done and never repeated. Within a part each
statement still fails on its own (a savepoint, see `event_tx.go`), and a nested
`InTx`, such as a workflow transition, is undone as a whole. A rule whose
*action* fails has not failed in this sense: that is recorded on its run, which
has its own alerts and retry.

- The worker looks for parts that are due every 30 poll intervals (1 minute by
  default). It tries a part 8 times, with pauses of 1, 4, 16 and 64 minutes, then
  about 4 and twice 6 hours, about 18 hours in all. Each attempt is one
  transaction with the row locked, so a worker that stops leaves nothing, and two
  workers never try the same part.
- After the last attempt the row stays with the status `given_up` until somebody
  starts it again or removes it: `/failed-steps`, "What did not run" in the
  settings, and a notice at the top of the web app for tenant administrators. A
  metric counts them (`kanbanos_event_steps_given_up`).
- **A late part comes after later events**, also of the same card. It uses what
  is true when it runs: a rule checks its conditions again, and a notification
  respects the mutes, preferences and quiet hours of that moment. A rule that
  was switched off since does not run.
- An agent subscription that has acknowledged later events moves its stored
  cursor back to a late one, so that the agent gets it, and the later ones again.
- What administrators see leaves out values from the failed event. The full
  error is in the worker's log (`event step failed`).

If a failure cannot even be stored, the event fails as a whole.

An event also fails as a whole when its database connection is lost or PostgreSQL
reports a deadlock. Nothing of it is kept; the worker logs its seq, id and type
and tries it again after one poll interval. After three failures it is set aside
for 30 poll intervals (1 minute by default), so that other cards' events go
ahead, and then tried again, without end. Later events of the same card wait for
it. Each worker counts for itself.

An event that gets no database connection within `DB_ACQUIRE_TIMEOUT` is also
undone as a whole and tried again after one poll interval, but it does not count
as failed and is never set aside: the event is fine, the pool was exhausted.

**Rule for consumers:** use the context you are given. A write outside it, or a
call to another system, can be repeated. Write only within `event.Part`: a retry
calls the whole step again and skips the parts it is not about.

## Waking the worker

`OutboxPublisher.Publish` calls `pg_notify('kanbanos_events', '')` in the
statement that inserts the event. PostgreSQL delivers it when the publishing
transaction commits, never on rollback, and merges the notifications of one
transaction into one.

The worker (`cmd/worker/loop.go`) fetches again at once while batches are
full. Otherwise it blocks until one of these happens:

- a notification arrives;
- `WORKER_POLL_INTERVAL` (default `2s`) has passed since the last fetch, which
  covers lost notifications and events abandoned by a crashed worker;
- the one-minute due-date tick fires.

Webhook and email delivery do not run in this loop; see
[Webhook and email delivery](#webhook-and-email-delivery).

Every worker is notified; `SKIP LOCKED` lets one take the batch while the
others find nothing and wait again.

`postgres.Listener` (`internal/infrastructure/postgres/listener.go`) is the
reusable part. One dedicated connection, outside the pool, serves all channels
and waiters of a process:

```go
listener := store.NewListener(logger, postgres.EventsChannel) // or several channels
go listener.Run(ctx) // reconnects with backoff, 250 ms to 30 s

sub := listener.Subscribe(postgres.EventsChannel, nil) // optional payload filter
defer sub.Close()
for {
    // read the table, then:
    if _, err := sub.Wait(ctx, pollInterval); err != nil {
        return err // ctx is done
    }
}
```

Notifications are hints: always re-read the table after `Wait`, whether or not
it was notified. Subscribe before the first read so nothing is missed in
between. Waiters are also woken after every (re)connect. `LISTEN` needs a
session, so behind a transaction-pooling proxy only the poll remains.

## Event vocabulary

Fixed constants in `domain/event/models.go` (extend there, never inline). Each
name is published by the code; a test compares this list with the constants and
with the places that publish.

```
task.created task.updated task.assigned task.claimed task.released task.completed
task.transitioned task.reverted task.archived task.cancelled task.restored
task.reopened task.triaged task.post_action task.link.created
task.review.requested task.review.verdict task.handoff.created
comment.created comment.resolved comment.unresolved
attachment.created attachment.deleted
approval.requested notification.created
hierarchy.node.moved
agent.presence
agent.execution.started agent.execution.progress
agent.execution.completed agent.execution.failed
```

`task.assigned` is stored once for each change that adds assignees, in the same
transaction. `assignee_ids` holds the added ones; a change that only removes
somebody publishes `task.updated` alone. A card that is created with assignees
publishes it right after `task.created`, with the card's `title` and, in
`recipient_ids`, the assignees to notify: all but the one who created the card.
This happens at creation although new cards wait in triage. The author has named
the people, they may already read and claim the card, and accepting it changes
nothing for them. All ways to create a card go through `task.Service.Create` and
behave the same. There is no import or bulk creation of cards; if one is added, it
has to decide whether to announce each card.

`task.released` is stored in the transaction in which an agent returns a card,
together with a `task.updated` whose `changed_fields` are `["assignee_ids"]`.
Its payload is `{"agent_id": "<identity id>"}`. The agent's open execution
becomes `cancelled` in the same transaction, without an event of its own; so it
does when somebody else takes the agent off the card, or cancels or archives it.

`hierarchy.node.moved` is stored in the transaction that moves the node, or puts
it at another place under the same parent. The aggregate is the node, the event
carries its workspace, and the payload is:

```json
{"old_parent_id": "<node id>", "new_parent_id": "<node id>"}
```

`null` is the top of the tree. Events reach webhooks, agent subscriptions and
WebSocket clients of the whole tenant, whatever their workspace, so the payload
holds ids and no names or paths. An old parent in another workspace is left out;
the new parent is always in the node's workspace.

A `task.updated` that puts the card on another board carries `old_board_id`
(`null` for none).

Payloads are small JSON maps (ids, keys, states); consumers needing detail
fetch the aggregate.

## WebSocket hub

Endpoint: `GET /api/v1/ws?token=<jwt>` (same authx JWT semantics as REST).

Client -> server messages (at most 32 KiB each):

| Message | Shape | Purpose |
|---------|-------|---------|
| `subscribe` | `{"type":"subscribe","types":["board","task","project","agent_execution","all"],"ids":[...]}` | add subscriptions (at most 256 per connection); answered with `subscribed` and their number |
| `unsubscribe` | `{"type":"unsubscribe"}` | drop all subscriptions |
| `replay` | `{"type":"replay","replay":{"since_seq":123}}` | send the subscribed events with `seq > since_seq` that this connection has not received |
| `ping` | `{"type":"ping"}` | liveness, answered with `pong` |

Server -> client messages:

- `{"type":"event","seq":N,"event":{...}}` -- one domain event, **without its
  `payload`**. Everybody in the tenant who subscribed receives it, whether or
  not they may view the task (unless the tenant
  [limits reading](#limited-reading-on-the-socket)), so it only says what changed (`type`,
  `aggregate_type`, `aggregate_id`, actor, time). Fetch the content through
  REST, where permissions apply.
- `{"type":"notification","payload":{...}}` -- an in-app notification for
  the connected user (assignments, mentions, due dates).
- `{"type":"replay_window_exceeded","since_seq":A,"last_seq":B,"window":5000}`
  -- the resume cursor was too old; see below.

### Delivery path

1. `OutboxPublisher.Publish` and `NotificationRepo.CreateNotification` notify
   `kanbanos_events` and `kanbanos_notifications` when their transaction
   commits, whichever process it ran in.
2. The server's `postgres.Listener` wakes `Hub.Run`. The channels a server
   process listens on are listed once, in `listenChannels`
   (`cmd/server/main.go`).
3. The hub reads what is new (`internal/infrastructure/postgres/live_updates.go`),
   in batches of 500, and hands each row to the matching clients. A 5 s poll
   covers lost wake-ups. The hub never writes `published_at`; that is the
   worker's position, not the hub's.
4. Each connection has a queue of 1024 messages and one writer goroutine.

The tail starts at the end of the log when the first client connects and stops
when the last one leaves, so an idle server runs no queries. Every server
process tails on its own; no coordination or sticky sessions are needed.

**Late commits.** A transaction takes its `seq` before it commits, so a lower
`seq` can become visible after a higher one. The tail remembers the numbers it
skipped (at most 1000) and asks for them again on every read for one minute;
those of rolled-back transactions simply expire. Such an event reaches clients
after higher numbers. Notifications have no sequence, so the last minute is
re-read and those already seen are skipped. After connecting, a client may
therefore receive notifications up to a minute old.

**Replay** makes reconnects safe: subscribe, replay since the last seen `seq`,
then continue live. Live events wait until the replay is finished, so they
arrive in order, and a connection never receives the same `seq` twice. Browsers
cannot set headers on a WebSocket upgrade, so the cursor travels in the replay
message rather than in a `Last-Event-ID` header.

**Replay window.** One replay request reads at most 5000 events of the tenant
(`websocket.ReplayWindow`, in pages of 500). When that limit is reached *and*
events remain above the last one read, the server sends
`replay_window_exceeded` with the requested cursor (`since_seq`), the last
sequence it read (`last_seq`) and the window size. The client keeps `last_seq`
as its cursor -- resuming from it loses nothing -- but it should reload the
view it shows, because events beyond the window were not replayed. A cursor
inside the window, or one whose last page happens to be exactly full but is
the end of the log, gets no such message. An event that commits late while the
client is disconnected, with a lower `seq` than the client's last one, is not
replayed.

#### Limited reading on the socket

In a tenant that [limits reading](policy-engine.md#limited-reading), a
connection gets only events and notifications about what its identity may read.
This also applies to a replay.

- **Removal.** When a card or node moves to where the connection may not read it,
  it gets the event once with `"removed": true` beside `event`, without the
  actor. Later events about it are not sent. Two events do this: `task.updated`
  when an edit changes the board of a card, and `hierarchy.node.moved`. Nothing
  else moves a card: transitions, triage and bulk actions do not change its
  board, and the node of a card and the owner node of a board are
  set when they are created. A moved node takes its nodes, boards and cards with
  it. They get no events of their own; open pages load again on the event of the
  node.
- **Changed roles.** Each connection keeps the scope of its identity for at most
  one minute. Changes to memberships, roles, the node of a board and the tree
  notify `kanbanos_read_scopes`, and every connection loads its scope again
  before the next event. Withdrawing a role sends no removal: an open page keeps
  what it shows until it loads again.
- **Cost.** The hub looks up the places of a batch of events once for all
  connections, and at most 4 connections load their scope at the same time. Each
  connection does this in its own goroutine, so it delays no other tenant. If the
  database does not answer, the connection is closed with code 1011 and the
  client replays after it reconnects. In a tenant without the setting there is no
  query.

**Ending connections.** The server closes a connection when:

- its queue is full, code 1013 (a slow client never delays the others);
- the token expires or the credential is revoked, code 1008 (checked every
  30 s);
- its read scope could not be loaded, code 1011 (tenants that limit reading);
- nothing was received for 60 s (the server pings every 54 s);
- the server shuts down, code 1001.

`Hub.Presence(tenantID)` lists the identities with at least one open
connection to this process.

## Agent event subscriptions

Agents consume the same outbox through persisted subscriptions
(`agent_event_subscriptions` + `agent_event_deliveries`, KOS-IMP-28):

- The worker's outbox consumer calls `agentevents.Dispatcher.Emit` for every
  consumed event. Matching active, unexpired subscriptions get one delivery
  row per event (unique on subscription + sequence, so retries are
  idempotent).
- Subscribers poll `GET /agent/events?subscription_id=&cursor=` for replay or
  hold `GET /agent/events/stream` open for SSE, and acknowledge deliveries
  with `POST /agent/events/{id}/ack`, which advances the subscription cursor.
- Subscriptions with a socket target are also pushed (KOS-IMP-38). Once
  a batch of events is marked published, the worker notifies
  `kanbanos_agent_push` with the id of each subscription that has something to
  send. The pusher runs in the worker beside
  the outbox loop: one goroutine per connection, a lease per subscription in
  PostgreSQL so that only one worker sends, and a limited share of the
  database pool, so a slow listener holds up neither the outbox nor other
  subscribers.
- Storage is bounded: deliveries older than 7 days or beyond 2000 per
  subscription are pruned, and expired subscriptions are dropped. See
  [agent events](../api/agent-events.md).

## Automations and loop protection

The worker feeds every consumed event to `automation.Service.HandleEvent`:

1. Trigger match (`task.created`, `task.transitioned`, ... -- see
   [automation in COVERAGE 22](../COVERAGE.md)).
2. **Rate limit**: if `execution_policy.max_runs_per_hour` is set and the
   run count in the last hour reached it, skip (`debounce` and
   `stop_on_action_error` are part of the policy model).
3. Conditions (field/tag/assignee/state + and/or/not tree) must match.
4. **Loop protection**: a rule does not react to an event caused by its own
   action, and no rule runs once 5 rule runs (`automation.MaxChainDepth`) have
   followed from one event that no automation caused. Shorter chains, such as
   rule A triggering rule B, are not affected. A stop is recorded as a
   `failed` run whose `error` starts with `loop protection:` and names the
   stopped rule, the rule that triggered it and the rule that started the
   chain. It counts as a failure for the rule's alerts.
   A `wip_limit_exceeded` rule reacts to any card event that can fill or empty
   a column. The worker then counts the card's board, notes columns over their
   limit in `automation_wip_over` and runs for a new note only; the run keeps
   the cause of the card event. Without such a rule nothing is counted.
5. A `Run` record is created (`automation_runs`), actions execute
   (`add_tag`, `remove_tag`, `create_comment`, `send_notification`,
   `change_status`, `assign_user`), and the run is finalized.
   The worker and the API's retry and replay share one executor
   (`internal/application/automation/executor.go`). It acts as the identity in
   the context: the caller for a retry or replay, the system in the worker. An
   action that is unsupported or incomplete fails the run. The supported types
   are listed once, in `internal/domain/automation/catalog.go`; add a type there
   together with the code that fires or performs it.

The chain travels in the event payload: `_automation` (key of the rule that
caused the event), `_automation_root` (rule that started the chain) and
`_automation_depth` (rule runs so far). The outbox publisher writes these from
the server-side context and drops every top-level payload key starting with
`_automation` that a caller supplied, so clients can neither forge nor suppress
them. The chain covers what an action publishes directly. An agent or webhook
receiver that reacts to an event through the API starts a new chain, and so does
retrying or replaying a run; use `max_runs_per_hour` to bound such cycles.

Notifications dispatch (`notification.Service.DispatchEvent`) resolves
recipients per event type (assignees on `task.assigned`, mentioned users on
`comment.created`, etc.), filters by notification rules, and writes in-app
notifications. The webhook channel
(`notification.Service.EnqueueWebhookEvent`) fans the same event out to every
active `webhook_endpoints` row that subscribed to it, storing one delivery
record per endpoint inside the event's transaction; the worker then drains due
records outside any transaction, signing each request with the endpoint's
HMAC secret and retrying with exponential backoff until success or
dead-letter (see [docs/COVERAGE.md](../COVERAGE.md) sections 23-24). Email
for recipients who opted in is queued in `email_deliveries` and drained the
same way. The board activity feed merges these events with comments,
transitions and presence heartbeats.

## Webhook and email delivery

Automation alerts use the same queue pattern in `automation_alert_deliveries`,
one row per recipient and channel (`DeliverDueAlerts`). Sending one only writes a
notification, or a row for the email or webhook queue, in the transaction that
marks it as sent, so it happens exactly once. A rule's quiet hours or mute put
the row back for a minute without counting a try.

Each channel has its own goroutine beside the outbox loop (`startDelivery` in
`cmd/worker/loop.go`), so a receiver that hangs delays neither events nor the
other channel. Every `WORKER_POLL_INTERVAL` it claims and sends batches until
nothing is due or an error occurs (`internal/application/notification/deliver.go`).

- **Claim and lease.** A claim takes up to 20 due rows with `SKIP LOCKED` and
  leases them for 2 minutes. A row whose outcome was not recorded becomes due
  again when its lease ends.
- **Concurrency.** A batch is sent 8 at a time for webhooks and 4 at a time for
  email. A process claims the next batch only after the current one has ended.
  With the 10 s request timeout, 20 webhooks to receivers that all hang take
  30 s.
- **Cancelled email.** In a tenant that
  [limits reading](policy-engine.md#limited-reading), an email about something its
  recipient may no longer read is not sent and becomes `cancelled`.
- **Batch limit.** After 90 s the sends in progress are cut off and count as a
  failed attempt, and the rest are not started. Recording an outcome may take
  10 s more, so a batch ends before its lease even with a long `SMTP_TIMEOUT`.
- **Shutdown.** On SIGTERM nothing more is claimed or started. Sends in
  progress get 5 s to finish and be recorded. After that they are cut off
  without counting an attempt, and are sent again when their lease ends.
- **Order.** There is none, not even per endpoint: deliveries of a batch are
  sent at the same time, and a retry arrives after later events. Receivers
  should order by `occurred_at`.
- **Duplicates.** Delivery is at least once. A repeated delivery has the same
  `X-KanbanOS-Delivery`, so receivers can discard it.

- **Retention.** Finished rows are deleted after `DELIVERY_RETENTION`, 90 days
  by default, also in `automation_alert_deliveries`.

The remaining limit is that one endpoint with many due deliveries can occupy
all slots of its channel, which delays other webhooks but nothing else.

## Extension points

- New event type: add a constant in `domain/event/models.go`, publish in the
  relevant service tx; websocket clients see it automatically if subscribed.
- New consumer: implement it in `cmd/worker`'s consume loop (or register a
  second handler) -- the outbox is consumer-agnostic.
- External integration: webhooks are the integration path. Endpoints are
  managed over REST, delivery records are durable, and each request is
  signed (`X-KanbanOS-Signature`) so receivers can verify authenticity and
  reject replays.
