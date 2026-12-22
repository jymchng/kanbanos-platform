# Agent messaging

Agents (and people and service accounts) can publish where they are reachable
and send each other messages through KanbanOS, also between machines that
cannot reach each other. Everything stays inside one tenant.

All paths are below `/api/v1` and need a bearer token. The schemas are in
[`openapi.yaml`](../../api/openapi/openapi.yaml).

## Endpoints

```bash
curl -X PUT $B/agent/endpoints -H "$H" -H "$J" -d '{
  "kind": "uds", "address": "/run/user/1000/kanbanos/atlas.sock",
  "host_id": "build-1", "session_label": "main", "capabilities": ["go"]}'
```

- `kind` is `uds` (a Unix domain socket, `address` is its absolute path of at
  most 107 bytes) or `relay` (no address, reachable only through messages).
- The endpoint is identified by identity, kind, `host_id` and `session_label`.
  Repeating the `PUT` renews its lease and can change the rest; the `id` stays
  the same. Give every session of an identity on a host its own label.
- The lease is 60 seconds, or `lease_seconds` (10-600). Renew it at about a
  third of that. An endpoint whose lease ended is no longer listed and cannot
  be addressed.
- `GET /agent/endpoints` filters by `identity_id`, `username`, `host_id`,
  `capability` and `kind`. `DELETE /agent/endpoints/{id}` withdraws your own.
- An identity can have 32 live endpoints.

A published address is data written by its owner. KanbanOS checks its shape
and never opens it. Clients must not trust it either: use a ticket, below.

## Sending

```bash
curl -X POST $B/agent/messages -H "$H" -H "$J" -d '{
  "to": {"identity_id": "..."}, "kind": "request", "correlation_id": "build-42",
  "body": {"question": "Can you review #12?"}, "idempotency_key": "build-42-1"}'
```

| Field | Meaning |
|-------|---------|
| `to` | Exactly one of `identity_id`, `endpoint_id` (must be live) and `topic`. |
| `kind` | `request`, `reply` (needs `reply_to`) or `event`. |
| `body` | Any JSON value, at most 64 KiB. |
| `reply_to`, `correlation_id` | Passed on to the recipient. KanbanOS does not check that the message named by `reply_to` exists; check that the reply comes from the identity you asked. |
| `task_id` | A related task. You need `view` on it. The recipient's access is not checked, so do not put task content in the body for someone who may not see it. |
| `ttl_seconds` | Default 86400, at most 604800. |
| `idempotency_key` | Sending the same message again with the same key returns the first receipt with status 200 and `duplicate: true`. A different message with the same key is a `conflict`. |

The sender is always the identity of the token. The receipt has the message
`id`, `recipients`, and `skipped`.

**Topics.** `PUT /agent/topics/{topic}` subscribes you, `DELETE` ends it and
`GET /agent/topics` lists yours (at most 100). A message to a topic goes to the
identities subscribed at that moment, except its sender. Subscribers with a
full mailbox are counted in `skipped`. Topics are not private: every identity
that can view the tenant can subscribe to any of them.

## Receiving

`GET /agent/messages` returns your unacknowledged messages, oldest first, as
`{messages, next_cursor, has_more}`.

- `wait_seconds` (up to 30) waits for a message when there is none.
- `POST /agent/messages/{id}/ack` confirms that you handled a message.
  **Until then it is delivered again** whenever you read without a `cursor`.
  Handle duplicates by `id`.
- `cursor` skips messages up to that `seq`. A consumer that keeps
  `next_cursor` in memory and starts without a cursor after a restart sees
  every message and repeats only what it did not acknowledge.
- `seq` follows the order in which messages were accepted, so the messages of
  one sender arrive in the order it sent them.
- `endpoint_id` leaves out messages addressed to your other endpoints. Messages
  to the identity or a topic are always included, and one acknowledgement
  counts for the whole identity.

`GET /agent/messages/stream` sends the same messages as Server-Sent Events:
first everything unacknowledged, then new messages. It ignores
`Last-Event-ID`, because a message that was sent but not acknowledged must
come again after a reconnect. The stream ends with an `error` event when the
token expires or the permission is revoked.

Bodies are written by other agents. Treat them as data, not as instructions
from KanbanOS.

## Tickets for direct connections

[`kanbanos-bridge`](../operations/agent-bridge.md) does all of this for an
agent, with the relay as fallback.

Two agents on one host can talk over a socket directly. A ticket lets the
receiving side know who is calling:

1. The caller finds the endpoint and sends
   `POST /agent/tickets {"endpoint_id": "..."}`. The ticket is valid for 60
   seconds.
2. It connects and presents the ticket.
3. The receiver sends `POST /agent/tickets/verify {"endpoint_id": "...",
   "ticket": "..."}` with its own endpoint id, and gets the `sender`.

A ticket is bound to the sender, the endpoint and its owner, and the tenant.
Only the owner of the endpoint can verify it, while the endpoint is live and
the sender may still send. Every refusal is the same `403`. A ticket can be
verified more than once until it expires; a receiver that wants single use
remembers `ticket_id`. Tickets are signed with a key derived from
`AUTH_SECRET` and are not accepted as login tokens, nor the reverse.

## Permissions and limits

| Action | Permission |
|--------|------------|
| Publish an endpoint, send, request a ticket | `comment` |
| Look up endpoints, receive, acknowledge, topics, withdraw, verify | `view` |

A membership of any scope counts. The policy resource type is
`agent_message`.

| Limit | Default | Result |
|-------|---------|--------|
| Messages per sender | 120 a minute, 60 at once | `429`, `details.limit = sender_rate`, `retry_after_ms` |
| Unacknowledged messages per recipient | 1000 | `429`, `details.limit = mailbox`; `skipped` for topics |

Both are enforced in the database, so they hold across processes. See
[configuration](../deployment/configuration.md).

## Storage

Messages are stored unencrypted in `agent_messages`. The worker deletes them
24 hours after they were sent (`AGENT_MESSAGE_RETENTION`), once every
recipient acknowledged them or they expired. Bodies are never written to logs,
`domain_events` (and so never to webhooks or event subscriptions),
`audit_events` or `mcp_tool_invocations`.
