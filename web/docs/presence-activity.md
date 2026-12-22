# Presence & activity: manual checklist

The page lives at `/workspaces/{ws}/agents/presence` (**Presence & Activity**
in the agents sidebar section). It has two panels:

- **Live presence** reads `GET /agent/presence` (`active_within_seconds`,
  `status`, limit/offset) and shows each agent's status dot, last-seen time,
  active task count and the tasks it reported (each opens the task drawer).
- **Board activity** reads `GET /boards/{id}/activity` (limit/offset), the
  merged newest-first feed of transitions, comments, presence heartbeats and
  task events. Kind/actor/task filters narrow the entries loaded so far;
  **Load older** fetches the next server page.

Automated coverage: `web/src/features/agents/__tests__/presenceActivity.test.ts`
covers the pure filtering, offset and label helpers. It runs in CI only; the
`Web build` job (`typecheck`, `build`, `npm test`) is the gate. The scenarios
below need a real browser.

## Setup

API at `:8080` with a migrated database, `cd web && npm run dev`, signed in as
a user who can view the board. Fixture-backed screenshots were taken with
`/agent/presence` and `/boards/{id}/activity` intercepted in the browser.

### Presence

- [x] Empty state names the selected window and explains that agents appear
      after a heartbeat (verified against the real API: 0 agents seen).
- [x] Status dot and label: available (green), busy (amber), offline (ink),
      disabled (red); the dot is `aria-hidden` and the status is written out.
- [x] Last seen is a `<time>` with the relative label and the absolute time in
      its `title`.
- [x] Active task count is a badge (`0 active` is neutral, more is amber).
- [x] Task chips show `#number title state` when the task resolves and fall
      back to the shortened id; clicking one opens the task drawer.
- [x] Window (5 min / 1 h / 24 h) and status selects refetch from the server.
- [x] Panel refetches every 30 s and offers **Refresh**; the footer says it is
      tenant-wide.
- [ ] A heartbeat arriving while the page is open updates the list without a
      reload (needs a working WebSocket; see gaps).

### Board activity

- [x] Board select switches the feed; the header shows the board's total.
- [x] Entries render kind badge, task link, summary, optional transition note,
      actor with initials, raw action and relative time.
- [x] Kind filter (all/transitions/comments/presence/task events), actor text
      (name or id) and task text (title or id) combine; **Clear filters**
      appears only when something is set.
- [x] Footer reports `Showing {filtered} of {loaded} loaded · {total} total`
      and warns that filters apply to loaded entries.
- [x] **Load older** requests the next offset page; the button disappears at
      the end ("End of feed").
- [x] Empty board feed, no-match state (with clear action) and the error state
      with **Try again** are distinct.
- [x] Loading shows skeletons, not a blank panel.
- [ ] Live invalidation after a transition/comment (needs a working WebSocket).

### Layout and accessibility

- [x] Two columns on a wide screen, stacked on a phone (390 px); no horizontal
      overflow at either width (`scrollWidth <= innerWidth` checked in the
      browser).
- [x] Headings are `h1` then `h2` per panel; the feed is an ordered list and
      presence an unordered list, each labelled.
- [x] Every input, select and button on the page has an accessible name
      (checked in the DOM; the task drawer opened from a task link has one
      pre-existing unnamed control, outside this page's markup).
- [x] Controls are native inputs/selects/buttons, so they keep keyboard focus
      and the global `:focus-visible` outline.
- [x] Badges and dots never carry meaning alone: the status, kind and counts
      are written out.

## Screenshots

Attached to the card (desktop 1440 px, phone 390 px):

- `presence-activity-real-desktop.png` / `-phone.png`: real endpoints, the
  presence empty state and the activity error state.
- `presence-activity-fixture-desktop.png` / `-phone.png`: populated presence
  and feed with intercepted fixtures.
- `presence-activity-filtered.png`: kind = presence.
- `presence-activity-task-drawer.png`: a task chip opened in the drawer.

## Gaps

- The running server is deployed at `58388d4`; its board-activity query still
  has the `jsonb ? uuid` bug fixed on main by `c66f30f`, so
  `GET /boards/{id}/activity` answers 500 in this sandbox. The page shows the
  error state with the server message until the deployment is upgraded.
- `POST /agent/presence` answers 404 for identities without an agent profile,
  so the signed-in human identity cannot create presence data here; the
  populated screenshots use fixtures.
- The WebSocket handshake fails in this sandbox (`/api/v1/ws` returns 500), so
  the live-invalidation items are unchecked; presence still polls every 30 s
  and the feed has **Refresh**. (A separate card tracks WebSocket updates.)
