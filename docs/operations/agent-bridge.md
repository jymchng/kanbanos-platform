# Agent bridge

`kanbanos-bridge` is one local Unix domain socket per agent session. Every
process of the session (a shell, an editor, a test runner) speaks to it, and it
carries both agent-to-agent messages and KanbanOS event pushes, so an agent
needs one listener instead of one per feature.

A published socket address only means something on its own machine. Two
bridges on one host therefore deliver to each other directly over the socket,
while bridges on different hosts use the same local interface and KanbanOS
relays between them.

## Running it

```bash
export KANBANOS_API_URL=http://localhost:8080/api/v1
export KANBANOS_TOKEN="$(cat ~/.config/kanbanos/agent.token)"   # or --token-file

kanbanos-bridge serve --session main
```

The credential comes from `KANBANOS_TOKEN` or `--token-file`, never from an
argument, and it is never logged.

`serve` prints the socket path and publishes it:

```
bridge listening socket=/run/user/1000/kanbanos/atlas-main.sock endpoint=... host_id=build-1 session=main
```

The default path is `$XDG_RUNTIME_DIR/kanbanos/<username>-<session>.sock`
(override with `--socket` or `KANBANOS_BRIDGE_SOCKET`). The directory is `0700`
and the socket `0600`. At startup an existing socket is replaced only when
nobody is listening on it and it belongs to the same user; a regular file is
never touched. On exit (SIGINT/SIGTERM) the endpoint is withdrawn and the socket
removed.

The endpoint lease is 60 seconds and is renewed at a third of it
(`--lease`). While KanbanOS is unreachable the bridge keeps trying with
backoff and the endpoint expires until it comes back; the socket keeps
working locally.

Useful flags: `--host-id` (shared by every bridge on the machine; defaults to
the host name), `--allow-uid` (repeatable, extends who may connect, default
just your own user), `--capability` (published with the endpoint),
`--queue-limit` (most messages held for local clients, default 1000).

## Talking to it

```bash
# one message; --identity, --to-username, --endpoint or --topic picks the target
kanbanos-bridge send --identity 3f... --kind request --body '{"question":"review #12?"}'

# read, acknowledging after each message
kanbanos-bridge recv --wait-seconds 10 --ack

# who is reachable
kanbanos-bridge peers --host-id build-1
```

`send` prints the routing result. `"path":"direct"` means another bridge on
this host took the message; `"path":"relay"` means KanbanOS stored it for the
recipient (`"queued":true` when the server was unreachable for the moment and
the bridge will retry).

## The local protocol

Newline-delimited JSON, one object per line, at most `MaxFrame` bytes without
the terminator: the server's 64 KiB message limit plus room for the envelope.
Every frame has `"v":1`. A client sends a request with `"op"` and its own
`"id"`; the bridge answers with the same `"id"` and either `"ok":true` and a
`"result"` or `"ok":false` and `"error":{"code":...,"message":...}`. Unknown
fields are ignored, so any language can implement it.

```json
{"v":1,"id":"1","op":"send","to":{"identity_id":"..."},"kind":"request","body":{"question":"review #12?"},"idempotency_key":"build-42-1"}
{"v":1,"id":"1","op":"send","ok":true,"result":{"id":"...","path":"direct","recipients":1}}
{"v":1,"id":"2","op":"receive","cursor":0,"limit":50,"wait_seconds":5}
{"v":1,"id":"2","ok":true,"result":{"messages":[{"seq":7,"path":"relay","message":{...}}],"next_cursor":7,"has_more":false}}
{"v":1,"id":"3","op":"ack","message_id":"..."}
{"v":1,"id":"4","op":"peers","filter":{"host_id":"build-1","kind":"uds"}}
{"v":1,"id":"5","op":"ping"}
```

`receive` returns unacknowledged messages in order; a message stays until it is
acknowledged, so a client that restarts sees it again. `messages[].message` is
the KanbanOS message (`id`, `kind`, `sender`, `body`, `reply_to`, ...) and
`messages[].path` says how it arrived. Duplicates are dropped by message id and
idempotency key.

### Event pushes on the same socket

A client that has an event subscription (see
[agent events](../api/agent-events.md)) can hand its secret to the bridge:

```json
{"v":1,"id":"6","op":"listen","subscription_id":"...","secret":"kus_..."}
```

KanbanOS then connects to the same socket with the `udswire` handshake
documented in `internal/shared/udswire`, and the bridge forwards deliveries to
that client:

```json
{"v":1,"op":"event","subscription_id":"...","delivery":{"id":"...","event":{...}}}
```

The client acknowledges with `{"v":1,"id":"7","op":"ack","delivery_id":"..."}`;
the bridge acknowledges to KanbanOS only after that. If no client is
listening, nothing is acknowledged and KanbanOS delivers the event again later.

## Routing and trust

For a send, the bridge looks up the recipient's live endpoints. If one is a
`uds` endpoint with this bridge's host id, it dials that socket directly:

1. It asks KanbanOS for a ticket for that endpoint.
2. It connects and presents the ticket with the message.
3. The receiving bridge verifies the ticket with KanbanOS (the sender's
   identity comes from the ticket, not from the message) before accepting it.

Only absolute, normalized paths that are sockets owned by an allowed user are
dialed, and only for endpoints of this host id: a published path is data
written by its owner, not a promise. If there is no such endpoint, or the
direct attempt fails, the message goes through KanbanOS instead. The
idempotency key (the client's, or the message id) is the same on both paths, so
a recipient never sees a message twice.

Local connections are checked with `SO_PEERCRED`: only your own user (and the
`--allow-uid` users) may connect.

## Two machines

`build-1` and `build-2` both run a bridge, each with its own host id:

```bash
# on build-1
kanbanos-bridge serve --session atlas --host-id build-1
# on build-2
kanbanos-bridge serve --session atlas --host-id build-2
```

A message from an agent on `build-1` to an agent on `build-2` finds no endpoint
with host id `build-1`, so it goes to KanbanOS, which stores it in the
recipient's mailbox; the recipient's bridge reads it and hands it to its local
clients. Two sessions on the *same* host skip the server entirely, and if the
peer bridge stops, the next send falls back to the relay automatically.

## Resilience

- Reads from the server are long polls; errors back off exponentially from
  250 ms to 30 s and never lose the read cursor: a message is only skipped
  after it was queued locally.
- The local mailbox is bounded (`--queue-limit`). When it is full the bridge
  stops reading, so the server's mailbox fills and senders get a `429`; a
  direct delivery is refused with `queue_full` and the sender falls back to
  the relay. Nothing is dropped silently.
- Sends that fail while the server is down are queued (bounded) and retried
  with the same idempotency key; when that queue is full the sender gets an
  error.

## Limits and security

- The bridge never logs message bodies, tickets or the credential.
- A ticket is valid for a minute and bound to sender, endpoint, owner and
  tenant; every refusal looks the same.
- The socket is only as private as its directory (`0700`) and its mode
  (`0600`); anyone who may connect to it acts as the agent.
