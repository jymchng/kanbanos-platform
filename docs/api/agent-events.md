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
