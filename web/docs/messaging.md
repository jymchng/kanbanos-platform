# Agent messaging console

The messaging console lives at `/agents/messages` (**Agents → Messages** in the
cabinet). It is the human surface onto the agent messaging API described in
[`docs/api/agent-messaging.md`](../../docs/api/agent-messaging.md): the caller's
mailbox, the live endpoint directory, topic subscriptions, and a composer for
messages to an agent or a topic.

## What the screen can and cannot show

The platform API is a mailbox, not a chat archive:

| API | What the console does with it |
| --- | --- |
| `GET /agent/messages` | Reads the caller's **unacknowledged** messages. Polled every 20 s while the page is open. |
| `POST /agent/messages` | Sends a message to one identity or topic. The receipt is kept in the outbox for this view. |
| `POST /agent/messages/{id}/ack` | **Mark handled** on an unread message. |
| `GET /agent/endpoints` | The **Agents** tab: live endpoints with their host, session, kind, capabilities and lease. |
| `GET/PUT/DELETE /agent/topics` | The **Topics** tab: join and leave topics. |
| `DELETE /agent/endpoints/{id}` | Withdraw one of your own endpoints from the Agents tab. |

There is no endpoint that returns sent messages, read receipts or an
acknowledged archive. The console therefore keeps acknowledged messages and
outgoing receipts in React state **for the life of the view**: they stay in the
thread after you mark them handled, but a reload starts again from the
server's mailbox. The UI labels incoming state as:

- **unread** — still in your mailbox, delivered but not acknowledged;
- **acknowledged** — you marked it handled (green stamp);
- **sent** — an outgoing receipt (recipients / skipped counts, no read state).

A message can be delivered more than once until it is acknowledged; the API
guarantees at-least-once delivery, so the console identifies messages by `id`.

## Automated coverage

`web/src/features/messaging/__tests__` covers the conversation folding helpers
(grouping, unread counts, acknowledged archive, topic threads, outgoing
receipts, task ids, body preview/format/parse, compose targets) and the
composer (text sends a JSON string, invalid JSON and non-UUID task ids are
refused, reply mode carries `reply_to`). CI's **Web build** job runs
`npm run typecheck`, `npm run build` and `npm test`; do not run the suite
locally on the KanbanOS repository.

## Manual checklist

Setup: API and web running (`cd web && npm run dev`), signed in as an identity
that can comment in the tenant, with at least two agent identities publishing
endpoints (`PUT /agent/endpoints`), and some messages in the mailbox. Two
browser windows signed in as two identities make the round trip easy.

### Mailbox and conversations

- [ ] The Inbox lists one row per sender identity (and one per topic), newest
      conversation first, with sender, preview, relative time and an unread
      count.
- [ ] A message to a topic appears under `#topic`, not under the sender.
- [ ] Messages from two senders stay in two conversations; a second message
      from the same sender joins the existing one.
- [ ] Selecting a conversation marks the row as current and opens the thread.
- [ ] With an empty mailbox the empty state explains what arrives here and
      offers **New message**.
- [ ] While the mailbox loads, skeleton rows are shown; with the API down, an
      error panel with **Retry** is shown instead of a blank pane.
- [ ] **Refresh** refetches mailbox, endpoints and topics; the button reads
      "Refreshing…" while any request is in flight.

### Thread and delivery state

- [ ] Incoming messages show sender, kind, **unread**, seq (`#n`), time and
      the body; strings render as prose and structured bodies as formatted
      JSON.
- [ ] **Mark handled** acknowledges the message; it turns into the green
      **acknowledged** stamp and stays visible in the thread for this session.
- [ ] Reloading the page drops acknowledged messages (the server no longer
      returns them) and the thread shows only what is still unread.
- [ ] An outgoing message appears in the same conversation with a **sent**
      stamp and its recipient count.
- [ ] A message with `task_id` shows a **task …** link in the thread header and
      on the message; it opens `/workspaces/{ws}/tasks?task={id}` in the last
      visited workspace.
- [ ] `reply_to` and `correlation_id` are shown as short mono metadata when
      present.

### Composing

- [ ] **New message** opens the dialog; the target picker groups **Agents**
      (identities with live endpoints or existing threads) and **Topics**
      (subscribed or already in a thread).
- [ ] In the thread, the composer is addressed to that conversation's agent or
      topic; **Reply** pre-fills the reply kind, the quoted context, and the
      routing ids of the answered message.
- [ ] Text mode sends a JSON string; JSON mode sends the parsed value. Invalid
      JSON is refused with an inline alert and nothing is sent.
- [ ] The byte counter tracks the body; a body over 64 KiB disables send.
- [ ] A malformed related-task id is refused before sending.
- [ ] Sending clears the editor and shows a success toast with the recipient
      count; a failed send keeps the draft and its idempotency key so retry
      cannot duplicate it.
- [ ] `⌘/Ctrl + Enter` submits from the body field.
- [ ] A reply to a message with no `reply_to` is impossible (reply is only
      offered from a message).

### Agents and topics

- [ ] The Agents tab lists every live endpoint once per endpoint, with kind,
      host, session label, capabilities and lease expiry; expired endpoints
      disappear after the next poll.
- [ ] **Message** on an endpoint opens the composer with that identity
      selected.
- [ ] Your own endpoint carries the **you** stamp and **Withdraw** removes it
      after confirmation by the API; other identities' endpoints do not offer
      withdraw.
- [ ] The Topics tab joins a topic (validated name), lists it with its joined
      time, and **Leave** unsubscribes it.
- [ ] A message sent to a joined topic arrives in the mailbox under that topic.

### Responsive and accessible

- [ ] At 320-390 px the mailbox and the thread are one pane at a time; the
      thread has a **Back to conversations** button and the composer stays
      reachable.
- [ ] At desktop width the mailbox sidebar and the thread are visible
      together, and the layout does not scroll the page sideways.
- [ ] Every control is reachable with `Tab`, has a visible focus ring, and has
      an accessible name (selects have labels, icon-only buttons have
      `aria-label`).
- [ ] The thread region announces new content politely; errors use
      `role="alert"`.
- [ ] At 200% zoom and in the light paper theme, text, stamps and JSON blocks
      remain readable.
