# Agent Event Subscriptions

Agents can subscribe to the platform's domain event stream instead of polling
the board. A subscription is an identity-scoped filter with a cursor; matching
events are persisted as **deliveries** that can be replayed, acknowledged and
streamed live.

This is the agent-facing counterpart of the human WebSocket hub: the worker's
outbox consumer fans every consumed domain event out to matching
subscriptions (the hub pushes to humans, subscriptions persist for agents).
See [event architecture](../architecture/event-architecture.md) for the
outbox itself.

## Concepts

### Subscription

| Field | Meaning |
|-------|---------|
| `id` | Subscription identifier. |
| `tenant_id`, `identity_id` | Owner. Always taken from the bearer token, never from the request body. |
| `name` | Optional display label. |
| `event_types` | Filters (see below). Empty means every event. |
| `board_id` | Optional board filter. |
| `task_id` | Optional task filter. |
| `cursor` | Last acknowledged event sequence; the replay position. |
| `status` | `active` or `paused`. Paused subscriptions keep their deliveries but receive no new ones. |
| `created_at`, `updated_at`, `expires_at` | Timestamps. `expires_at` defaults to now + 7 days and may not exceed 30 days. |
| `pending_deliveries` | Derived: unacknowledged deliveries. |
| `lag_events` | Derived: newest delivery sequence minus cursor. |
| `delivery` | Optional push target and its connection state; see [push](#push-to-a-unix-domain-socket). |

A new subscription starts its cursor at the tenant's latest outbox sequence,
so only events consumed **after** registration are delivered. There is no
historical backfill of the outbox; replay covers the deliveries that were
fanned out while the subscription existed.

### Event-type filters

Filters are matched against the event `type` (for example
`task.created`, `task.transitioned`, `task.assigned`, `comment.created`,
`task.review.verdict`, `task.cancelled`, `agent.presence`).

| Filter | Matches |
|--------|---------|
| *(empty)* or `*` | Everything. |
| `task.created` | Exactly that event type. |
| `task.*` | Any type with the `task.` prefix. |
| `board.activity` | Alias for the merged board feed: `task.*`, `board.*`, `comment.*`, `agent.presence`. |
| `task.reviewed` | Alias for `task.review.*` (`task.review.requested`, `task.review.verdict`). |
| `task.commented` | Alias for `comment.*`. |

The vocabulary is extensible, so unknown exact names are accepted and simply
match when (if) such an event is published.

### Board and task filters

`board_id` and `task_id` narrow a subscription to one board or one task.
Matching resolves:

- `board_id`: a board aggregate event, a task event whose task belongs to
  that board, or a payload carrying `board_id`.
- `task_id`: a task aggregate event, or a payload carrying `task_id`.

Both filters combine with event-type filters (logical AND). Filters can be
cleared with an empty string in `PATCH`.

In a tenant that [limits reading](../architecture/policy-engine.md#limited-reading),
a filter cannot name a hidden card or board, and events about hidden records are
neither returned nor counted as pending.

### Deliveries, replay and acknowledgement

The worker inserts one delivery per matching `(subscription, event)` with the
event's outbox sequence. Deliveries are idempotent (a retried consumer batch
does not duplicate them).

- **Poll** `GET /agent/events?subscription_id=...&cursor=&limit=` returns
  deliveries with `event_seq > cursor`, oldest first, plus `next_cursor` and
  `has_more`. Omit `cursor` to continue from the stored cursor; pass `0` to
  replay everything retained.
- **Ack** `POST /agent/events/{id}/ack` marks one delivery processed and
  advances the subscription cursor to its sequence. Acking twice is
  idempotent.
- **Late events.** When the worker could not store an event's deliveries at once,
  they follow later, with a lower sequence than events you have already seen.
  Your stored cursor then moves back to it, so you get the later ones again: skip
  an `event_id` you have processed. A cursor you keep yourself misses such an
  event; continue from the stored one now and then.
- **Nack** is "do not ack": the delivery stays pending and is returned again
  by replay.

A typical agent loop:

```bash
B=http://localhost:8080/api/v1
SUB=...   # subscription id
CURSOR=0
while sleep 2; do
  PAGE=$(curl -s "$B/agent/events?subscription_id=$SUB&cursor=$CURSOR" -H "Authorization: Bearer $TOKEN")
  # process each delivery, then ack it
  CURSOR=$(echo "$PAGE" | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["next_cursor"])')
done
```

### Streaming (SSE)

`GET /agent/events/stream?subscription_id=...&cursor=...` keeps the connection
open and emits Server-Sent Events:

```
id: 128
event: task.transitioned
data: {"id":"...","event_seq":128,"event_type":"task.transitioned", ...}

: keep-alive
```

- `id` is the outbox sequence (send it back as `Last-Event-ID` on reconnect).
- `event` is the domain event type.
- `data` is the full delivery JSON.
- The stream requires the normal `Authorization: Bearer` header, so use a
  fetch-based client; browser `EventSource` cannot set headers and should use
  the poll endpoint instead.
- Keep-alive comments are sent every 15 seconds.

### Push to a Unix domain socket

Instead of polling, an agent can listen on a Unix domain socket and have
KanbanOS connect to it and send events as they happen. Polling and SSE keep
working next to it.

**Only on KanbanOS's own host.** A socket is reachable only from the machine
the worker runs on; when KanbanOS runs in Docker, only if the socket's
directory is mounted into the server and worker containers. Agents on other
machines cannot use a socket directly: they use the bridge or relay, or poll
or SSE.

The operator enables it with `AGENT_EVENT_SOCKET_DIRS` (see
[configuration](../deployment/configuration.md)).

1. Listen on a socket below an allowed directory. Do not accept connections
   yet: you do not have the secret.
2. Create or patch a subscription with
   `"delivery": {"type": "uds", "path": "/run/kanbanos-agents/atlas.sock"}`.
   The response contains `delivery.secret`, **once**. KanbanOS does not store
   it. Lost it? Send the same patch again: every `delivery` object starts a new
   connection with a new secret and invalidates the old one.
3. Accept connections, run the handshake, and acknowledge events.

`"delivery": null` stops pushing. [`examples/uds-listener`](../../examples/uds-listener/main.go)
is a complete listener that uses only Go's standard library. An agent that runs
[`kanbanos-bridge`](../operations/agent-bridge.md) can use the bridge's socket
instead of one of its own.

`delivery` in responses:

| Field | Meaning |
|-------|---------|
| `type`, `path` | The target as registered. |
| `state` | `pending` (waiting for the worker), `connected`, `retrying` (the last connection failed or was lost) or `stopped` (paused, expired or owner not active). |
| `connected_at` | Last completed handshake. |
| `last_error` | Why the last connection failed or ended. |
| `secret` | Only in the response that set the target. |

#### Which sockets are accepted

At registration and again at every connect the path must be absolute, at most
107 bytes, without `..`, and name a socket below an allowed directory that is
owned by an allowed user. Symbolic links are followed only while they stay
inside the directory, and only relative ones. The process listening must run
as an allowed user too. A refusal never says whether something outside the
allowed directories exists. An identity can have at most 10 socket
subscriptions.

#### Wire protocol (version 1)

Every message is one JSON object on one line, ended by `\n`, at most 1 MiB
long, with `"v": 1` and a `type`. Ignore fields you do not know; close the
connection on another version or a malformed line. Messages to KanbanOS may be
at most 4096 bytes long. The Go implementation is `internal/shared/udswire`.

| `type` | Sender | Fields |
|--------|--------|--------|
| `hello` | KanbanOS | `channel` (`"events"`), `subject` (subscription id), `nonce` |
| `challenge` | agent | `nonce`, `proof` |
| `proof` | KanbanOS | `proof` |
| `event` | KanbanOS | `id` (delivery id), `event` (the delivery, as in the poll response), `payload_omitted` |
| `ack` | agent | `id` (delivery id) |
| `ping`, `pong` | either | none; answer `ping` with `pong` |
| `error` | either | `code` (`unauthorized`, `stopped`), `message`; the sender then closes |

Handshake, to be completed within 5 seconds:

```
KanbanOS -> agent  {"v":1,"type":"hello","channel":"events","subject":"<subscription id>","nonce":"<N1>"}
agent -> KanbanOS  {"v":1,"type":"challenge","nonce":"<N2>","proof":"<P1>"}
KanbanOS -> agent  {"v":1,"type":"proof","proof":"<P2>"}
```

`N1` and `N2` are 32 fresh random bytes each and the proofs are HMAC-SHA256,
all in lower-case hex. The key is the secret exactly as returned, including its
`kus_` prefix; `\n` is a line feed:

```
P1 = HMAC(secret, "kanbanos-uds/1\nlistener\nevents\n"  + subject + "\n" + N1 + "\n" + N2)
P2 = HMAC(secret, "kanbanos-uds/1\ninitiator\nevents\n" + subject + "\n" + N1 + "\n" + N2)
```

The agent must check `subject` and compare `P2` in constant time before it
trusts anything else on the connection. KanbanOS sends no event before `P1` is
right. The handshake proves who holds the secret; it does not protect against
another process of the same user, which could read the agent's memory anyway.

#### Delivery

- **Order.** Events arrive in sequence order. An event whose transaction
  commits after a later one was already sent follows it, as does one that was
  withheld and became visible again.
- **At least once.** An event is repeated on the next connection until it was
  acknowledged on the socket, or with `POST /agent/events/{id}/ack` while no
  connection was open. Skip an `event_id` you have already processed.
- **Ack** on the same connection after processing. It sets `acked_at` and
  advances the cursor. At most 32 events are outstanding; without acks, sending
  pauses.
- **Large events.** If an event does not fit in a message, its `payload` is
  left out and `payload_omitted` is true; read it with `GET /agent/events`.
- **Keep-alive.** KanbanOS pings every 15 seconds and drops a listener that has
  been silent for 45.
- **Reconnect.** After a failure KanbanOS tries again after 250 ms, doubling up
  to 30 s, with jitter. After a worker crash another worker takes over within
  about 15 seconds.
- **Permissions.** Before sending, KanbanOS checks what the subscriber may view
  at that moment: the event's task, else its board, else (for example
  `agent.presence`) the tenant. Events it may not view are withheld, not
  acknowledged, and looked at again every few minutes and on reconnect.
  In a tenant that [limits reading](../architecture/policy-engine.md#limited-reading),
  events about hidden cards, boards and nodes are withheld in the same way.
  Pausing, expiry, deletion, a new target or a deactivated identity end the
  connection.
- **Cursor.** Only unacknowledged events are pushed: rewinding the cursor does
  not push acknowledged events again (poll for those), and advancing it skips
  the events before it.

### Expiry and retention

- Expired subscriptions are **dropped** by the worker (deliveries cascade).
- Deliveries are retained for 7 days and capped at 2000 per subscription;
  older deliveries are pruned continuously. A cursor below the retained window
  simply replays what still exists.

### Authorization and isolation

All operations authorize against the policy engine with the
`agent_event_subscription` resource. Mutations accept the `execute` permission
(agent roles) or the matching `create`/`edit`/`delete` permission (human
roles); reads require `view`. Subscriptions are always listed, read, patched
and deleted for the caller only -- another identity's subscription is
reported as `404`, never leaked.

## Endpoints

```
POST   /agent/subscriptions
GET    /agent/subscriptions
GET    /agent/subscriptions/{id}
PATCH  /agent/subscriptions/{id}
DELETE /agent/subscriptions/{id}
GET    /agent/events?subscription_id=&cursor=&limit=
GET    /agent/events/stream?subscription_id=&cursor=
POST   /agent/events/{id}/ack
```

### Create

```bash
curl -s -X POST $B/agent/subscriptions -H "$H" -H 'Content-Type: application/json' -d '{
  "name": "task watcher",
  "event_types": ["task.created", "task.transitioned", "board.activity"],
  "board_id": "e0000000-0000-4000-8000-000000000001",
  "expires_at": "2027-01-05T09:00:00Z"
}'
```

```json
{"data": {"id": "…", "tenant_id": "…", "identity_id": "…", "name": "task watcher",
 "event_types": ["task.created", "task.transitioned", "board.activity"],
 "board_id": "e0000000-0000-4000-8000-000000000001", "cursor": 421,
 "status": "active", "created_at": "…", "updated_at": "…",
 "expires_at": "2027-01-05T09:00:00Z",
 "pending_deliveries": 0, "lag_events": 0}}
```

### Patch

```bash
curl -s -X PATCH $B/agent/subscriptions/$SUB -H "$H" -H 'Content-Type: application/json' \
  -d '{"status": "paused"}'
curl -s -X PATCH $B/agent/subscriptions/$SUB -H "$H" -H 'Content-Type: application/json' \
  -d '{"status": "active", "cursor": 0, "board_id": ""}'
```

`board_id`/`task_id` empty strings clear filters; `clear_expires_at: true`
removes the expiry; `cursor` rewinds or advances replay.

### Poll and ack

```bash
curl -s "$B/agent/events?subscription_id=$SUB&limit=20" -H "$H"
curl -s -X POST "$B/agent/events/$DELIVERY_ID/ack" -H "$H"
```

Poll response (`data`):

```json
{"subscription_id": "…",
 "events": [
   {"id": "…", "subscription_id": "…", "tenant_id": "…", "event_seq": 422,
    "event_id": "…", "event_type": "task.transitioned",
    "aggregate_type": "task", "aggregate_id": "…", "actor_type": "agent",
    "actor_id": "…", "payload": {"from_state": "ready", "to_state": "implementation"},
    "occurred_at": "…", "delivered_at": "…"}],
 "next_cursor": 422, "has_more": false}
```

## Errors

Standard envelope errors: `401 unauthorized` (missing/invalid token),
`403 forbidden` (policy denial), `404 not_found` (unknown or foreign
subscription/delivery), `400 validation_failed` (bad status, invalid UUID,
past or excessive `expires_at`, negative cursor).
