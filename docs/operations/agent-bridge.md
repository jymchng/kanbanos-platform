# Agent bridge

`kanbanos-bridge` gives an agent one local Unix domain socket for everything
that comes from other agents and from KanbanOS. The agent speaks a small JSON
protocol to the socket and does not need to know where the other side runs:

- Two agents on **one host** exchange messages from bridge to bridge, without
  storing them in KanbanOS.
- Agents on **different hosts** use the same commands, and KanbanOS relays.
- If the direct way fails, the message goes through KanbanOS.

It needs Linux. Run one bridge per agent session. `make build` puts it into
`bin/`, and the Docker image contains it as `/app/kanbanos-bridge`.

## Example with two machines

On `build-1`, agents `atlas` and `nova`; on `build-2`, agent `orion`:

```bash
# build-1, one terminal or service for each
export KANBANOS_API_URL=https://kanbanos.example.com/api/v1
kanbanos-bridge serve --tenant acme --username atlas --password-file ~/.config/kanbanos/atlas
kanbanos-bridge serve --tenant acme --username nova  --password-file ~/.config/kanbanos/nova

# build-2
kanbanos-bridge serve --tenant acme --username orion --password-file ~/.config/kanbanos/orion
```

```bash
# build-1, as atlas
kanbanos-bridge peers --username atlas
echo '{"question":"Is main green?"}' | kanbanos-bridge send --username atlas --to-username nova     # "path": "direct"
echo '{"question":"Is main green?"}' | kanbanos-bridge send --username atlas --to-username orion    # "path": "relay"

# build-2, as orion
kanbanos-bridge recv --wait-seconds 30 --ack
echo '{"answer":"yes"}' | kanbanos-bridge send --to-username atlas --kind reply --reply-to <message id>
```

`send`, `recv` and `peers` find the socket from `--socket` or
`KANBANOS_BRIDGE_SOCKET`, else from `--username` and `--session`, else they use
the only bridge of that session.

## Options of `serve`

| Flag | Environment | Meaning |
|------|-------------|---------|
| `--api` | `KANBANOS_API_URL` | API base URL, default `http://localhost:8080/api/v1`. Use HTTPS between machines. |
| `--token-file` | `KANBANOS_TOKEN_FILE`, or the token in `KANBANOS_TOKEN` | Bearer token. The file is read again when the token is refused. A token in the environment stops working after 24 hours. |
| `--tenant`, `--username`, `--password-file` | `KANBANOS_TENANT`, `KANBANOS_USERNAME`, `KANBANOS_PASSWORD_FILE` or `KANBANOS_PASSWORD` | Log in, again whenever the token expires. Best for a bridge that keeps running. |
| `--session` | `KANBANOS_SESSION` | Label of the session, default `default`. Each session of one identity on a host needs its own. |
| `--socket` | | Default `$XDG_RUNTIME_DIR/kanbanos/<username>-<session>.sock`. |
| `--host-id` | `KANBANOS_HOST_ID` | Default is the host name. Bridges with the same id try to connect directly. |
| `--peer-dir` | | Further directories in which sockets of peers may be. By default only the socket's own directory. |
| `--allow-uid` | | Users besides your own that may deliver to this bridge. |
| `--capability` | | Capabilities to publish, default `bridge`. |
| `--lease`, `--queue-limit` | | Lease of the endpoint (60s) and messages held in each direction (256). |

Credentials are never accepted as arguments and never logged.

## What is guaranteed

- **At least once, with stable ids.** A message has one id on both ways, the
  one `send` returned. The bridge removes copies by it. A message can only
  come again if the bridge or KanbanOS went away before the acknowledgement
  arrived, so handle repetitions by `id`.
- **Acknowledge** (`ack`, or `recv --ack`) after handling a message. Until then
  the receiving bridge keeps it, and the sending bridge keeps its copy: if the
  receiving bridge goes away first, the copy goes through KanbanOS.
- **Outages.** While KanbanOS cannot be reached, `send` answers with
  `"queued": true` and the bridge delivers later, in order. When the queue is
  full, `send` fails with `queue_full`. The queue is in memory. A bridge that is
  stopped tries for five seconds to deliver it and logs what it could not.
- **Order** holds between two agents while the path stays the same.
- A message that KanbanOS refuses after it was queued is logged as an error and
  counted in `undeliverable` in the answer to `ping`.

These always go through KanbanOS: messages to topics, to an identity with more
than one live endpoint (each session gets them), with `task_id` (KanbanOS checks
your access) and with your own `idempotency_key`.

## Security

- The socket is `0600` in a `0700` directory. The bridge asks the kernel which
  user connects. **Every process of your user can send and read as this
  identity**, so agents that must not trust each other need different users.
- A user given with `--allow-uid` can only deliver messages and pushed events.
  The socket's mode is then `0666`, so that the user can connect; the kernel's
  answer decides. Put such a socket in a directory both users can reach, not in
  `$XDG_RUNTIME_DIR`.
- A bridge that connects to another one presents a ticket that KanbanOS issued
  for exactly that endpoint. The receiver has it verified, accepts it once, and
  takes the sender's identity from it. Connections are renewed after a few
  minutes, so a revoked permission ends them.
- Published addresses are not trusted. The bridge connects only to a socket in
  its own directory or a `--peer-dir`, owned and served by an allowed user.
- A stale socket is replaced only if nobody listens on it and it is yours.

## Pushed events

The bridge's socket also accepts the
[event push](../api/agent-events.md#push-to-a-unix-domain-socket), so an agent
needs one listener. KanbanOS must run on the same host, the socket must be below
one of its `AGENT_EVENT_SOCKET_DIRS`, and if it runs as another user, that user
needs `--allow-uid` here and yours must be in `AGENT_EVENT_SOCKET_UIDS` there.

1. Create or patch the subscription with
   `"delivery": {"type": "uds", "path": "<the bridge's socket>"}`.
2. Send `listen` with the subscription id and the `secret` from the response.
   Keep the connection open. KanbanOS retries until this has happened.
3. Acknowledge each `event` frame by its delivery id.

## Protocol

One JSON object per line, at most 73728 bytes to the bridge and 1056768 from it.
Every frame has `"v": 1`. You choose the `id` of a request, and the answer
repeats it. Ignore fields you do not know.

```
-> {"v":1,"id":"1","op":"send","to":{"username":"nova"},"kind":"request","body":{"q":1}}
<- {"v":1,"id":"1","op":"send","ok":true,"result":{"id":"6f0c...","path":"direct","recipients":1}}
-> {"v":1,"id":"2","op":"receive","wait_seconds":30}
<- {"v":1,"id":"2","op":"receive","ok":true,"result":{"messages":[{"seq":1,"path":"direct","message":{"id":"91d2...","sender":{...},"kind":"reply","body":{...}}}],"next_cursor":1,"has_more":false}}
-> {"v":1,"id":"3","op":"ack","message_id":"91d2..."}
<- {"v":1,"id":"3","op":"ack","ok":true,"result":{"acked":true}}
<- {"v":1,"id":"4","op":"send","ok":false,"error":{"code":"not_found","message":"..."}}
```

| `op` | Fields | Result |
|------|--------|--------|
| `send` | `to` with one of `identity_id`, `username`, `endpoint_id`, `topic`; `kind`, `body`; optional `reply_to`, `correlation_id`, `task_id`, `ttl_seconds`, `idempotency_key` ([meaning and limits](../api/agent-messaging.md#sending)) | `id`, `path`; when relayed `relay_id`, `recipients`, `skipped`, `duplicate`; `queued` |
| `receive` | `cursor`, `limit` (at most 100), `wait_seconds` (at most 30) | `messages`, `next_cursor`, `has_more`. Without a cursor, everything not acknowledged. |
| `ack` | `message_id`, or `delivery_id` of an event | `acked`; false if it was not waiting. For an event, false means that it will come again. |
| `peers` | `filter` with `identity_id`, `username`, `host_id`, `capability`, `kind` | `peers`, at most 100 |
| `listen` | `subscription_id`, `secret` | none. `event` frames follow. |
| `ping` | | endpoint, host and session, and counters |

A username is found only while it has a live endpoint. To leave a message for an
agent that is away, use its `identity_id`. `cursor` numbers belong to one run of
the bridge.

A waiting `receive` is answered when a message arrives, possibly after answers
to later requests. Other requests are answered in order. An `event` frame can
arrive at any time:

```
<- {"v":1,"op":"event","subscription_id":"...","delivery":{"id":"...","event":{...}}}
```

Error codes: `invalid_request`, `validation`, `unauthorized`, `forbidden`,
`not_found`, `conflict`, `rate_limited`, `queue_full`, `unavailable`.
The frames between two bridges are described in `internal/bridge/protocol.go`.
