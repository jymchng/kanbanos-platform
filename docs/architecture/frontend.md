# Frontend Architecture

The web UI is implemented: a React 19 + TypeScript SPA under `web/`, built
with Vite and Tailwind, talking to the same `/api/v1` REST and WebSocket
surfaces as every other client. It uses the "Reading Room" visual design
(typography, color tokens and layout) introduced in the redesign. It is a
separate static app (nginx in the compose image); the Go backend never
serves HTML.

Status per area is tracked in [COVERAGE.md](../COVERAGE.md) rows 21 and 28;
manual UI checklists live in [`web/docs/`](../../web/docs/board-ux.md).

## Stack and structure

React 19 + TypeScript (strict) + Vite (Node 22), TanStack Query for server
state, React Router for routing, Tailwind for styling.

```
web/
  src/
    main.tsx, App.tsx     router + providers
    lib/                  api.ts (typed REST client + envelope/error handling),
                          ws.ts (WebSocket client with replay + backoff),
                          terminology.ts, workspace.ts, format.ts
    features/             one folder per area:
                            auth/, shell/, board/, task/, hierarchy/,
                            notifications/, agents/, agent/, admin/
    components/ui/        shared primitives (Button, Card, Dialog, Drawer,
                          Table, Tabs, Input, Select, Badge, Toast, ...)
    components/feedback/  ErrorBoundary, Toast
  Dockerfile, nginx.conf  Node 22 build -> nginx image with API/WS proxy
```

Routes (`App.tsx`): login, workspace dashboard, hierarchy, board, task list,
the four designers (hierarchy, workflow, entity, board), agents admin, agent
dashboard, review queue, automations, settings, the agent console, the live
agent-events console and the notification inbox.

## Configuration-driven navigation

The shell does not hardcode "Projects > Boards". It lists the workspaces the
caller can access, then renders navigation from the workspace's hierarchy
roots and boards (`/hierarchy/search`, `/boards`), so a tenant that says
Program > Laboratory > Experiment sees exactly that. Labels come from the
terminology layer, not from engineering copy.

## Terminology

Tenant config carries a terminology map (`task`, `board`, `project`,
`assignee`, `status`). On login the app reads the effective `naming`
configuration and caches overrides in `localStorage`; the settings page can
edit the tenant map through `PUT /tenants/{id}`. Settings and the board designer
send the version they loaded; when someone else saved meanwhile, a dialog lists
what changed and offers to load it or to save again. `useTerminology()` resolves
labels throughout the shell and board. UI strings are not
translated (COVERAGE 3).

## Ready-made automation rules

`features/admin/readyMadeRules.json` holds the rules that "New rule" offers, with
the sentence shown for each and what it asks. To add one, or change one:

1. Edit the JSON. Say in the sentence only what the server does; events for
   created and moved cards name no board, for example, so such a rule applies to
   every board.
2. Run `npx vitest run readyMadeRules -u`. It writes what the web app would send
   to `tests/integration/testdata/ready_made_rules.json`.
3. Add a scenario to `tests/integration/ready_made_rules_test.go`. It saves each
   rule through the API, lets the real worker run it, and checks the effect. It
   fails for a rule without a scenario.

`copyRule.ts` lists every place in a rule that depends on a board. A new setting
that names a board, state, column, transition, card type or template belongs
there too, or copies for another board keep the old value.

## Locale-aware formatting

Dates, times, relative times, durations, counts and percentages shown to people
go through `src/lib/format.ts`, which wraps cached `Intl` formatters. The locale
is the tenant's `config.locale` (`src/lib/locale.ts`): read from
`GET /tenants/{id}` at login and once per shell load, cached in `localStorage`,
and editable in settings. A missing, malformed or unknown tag falls back to the
browser's locale.

- Saving a locale in settings applies in that tab without a reload. Other open
  tabs and other people pick it up on their next page load.
- A locale change re-renders pages in place, so typed text and open dialogs
  survive. Add pages to `App.tsx` with `localizedPage`; a `memo` component that
  formats values calls `useLocale()` itself. `formatGuard.test.ts` checks both.
- Relative times are compact in English ("3d ago") and use the locale's short
  wording elsewhere ("il y a 3 j"). A locale for which `Intl` only has signed
  numbers ("-3 min") shows the date instead.
- Leave machine-readable values alone: `dateTime` attributes, inputs, API
  payloads, stored names. Card numbers, versions, sequence numbers and row ordinals are
  identifiers and stay unformatted too.
- Use `formatDay` for calendar days (`YYYY-MM-DD`) so they do not shift with the
  time zone. Everything else is shown in the browser's time zone; the tenant
  `timezone` is not applied.
- `src/lib/formatGuard.test.ts` fails on `toLocale*String` or `Intl` use outside
  the helper.

## Dynamic forms

Task and entity attribute schemas drive the forms: the task drawer renders the
task's `attributes` generically, and the entity/task designers edit the
schema documents themselves. One renderer exists per attribute type (text,
long_text, rich_text, integer, decimal, boolean, date, datetime, duration,
url, email, phone, single_select, multi_select, user_reference,
agent_reference, entity_reference, file_attachment, json, formula, rating,
currency); `required` + `validation` produce client-side checks, and sections
map to form panels with `read_only`/`sensitivity` controlling rendering.
Validation stays server-side -- `validation_failed` responses are surfaced
inline rather than re-implemented in the client. `formula` attributes are
computed by the server (typed AST with whitelisted functions,
dependency-checked); the client renders the computed value read-only and
never evaluates expressions itself.

## Board interactions

- The board consumes `GET /boards/{id}/snapshot`: columns come from the board
  definition; cards carry `state_key`, `position`, `version`. Columns
  virtualize long card lists and cards are memoized.
- An admin-gated "New board" dialog (sidebar and Board Designer) is shown
  only when the caller's memberships grant `configure`; it creates a board
  with name, key, type, workflow, task types and owner node.
- Column membership is by `state_keys` -- a column may show several workflow
  states; WIP usage/limits come pre-computed (`wip_usage`, `over_limit`).
- Drag-and-drop means a workflow **transition**: the UI resolves
  `/tasks/{id}/transitions` for the target column. Exactly one match moves
  immediately (optimistic snapshot, WIP counters included); several matches
  open a chooser; none shows an info toast and the card stays put. On API
  error the previous snapshot is restored and an error toast explains why.
- Keyboard: `m` opens the move menu, arrow keys move between columns, Enter
  opens the task drawer and Escape closes overlays; moves are announced in a
  polite live region.
- The card menu ("...") offers Open, Move, Assign and Cancel, so phones can
  move cards without dragging.
- Ctrl K (`CardSearchPalette`) searches the cards of the workspace with
  `GET /tasks?find=`. Results go below commands that contain the text and above
  loose matches; an earlier text's results are never offered for a newer text.
- Filters (search text, type, priority, assignee, tag) combine with AND
  across groups and OR within one. Saved views persist the filter set through
  `GET/POST/DELETE /views`: the Views menu applies, saves, renames, shares,
  deletes and marks a per-board default, keeps the active view and filters in
  the URL, and falls back to `localStorage` when the API is unavailable.
- Cancelling a card asks for a mandatory reason (board card menu and task
  drawer), moves it to the terminal cancelled state, and offers restore.
- Board, list and calendar views switch in the board page; the calendar
  renders board tasks by date and supports drag-to-reschedule.
- Live updates come from the WebSocket client (`lib/ws.ts`): subscribe to
  `{types:["board"], ids:[boardId]}`, apply `task.*` events, replay since the
  last sequence after a reconnect. One socket serves the tab; reconnects use
  capped exponential backoff with jitter and resubscribe before replaying, so
  no event is lost across a drop. The header indicator (`features/realtime`)
  shows connected / reconnecting / offline with a screen-reader label, and
  offers "Reload to catch up" when the server reports the cursor was older
  than its replay window.

The manual test checklist for all of this is
[`web/docs/board-ux.md`](../../web/docs/board-ux.md).

## Collaboration surfaces

- **Task drawer** (`features/task/`): Details / Comments / Activity tabs,
  with the workflow moves above them. Details also edits priority and due date.
  Records known by id only are shown by name (`RecordName`). Comments renders comment threads with reply and resolve, Activity merges
  transition history and comments, and review verdicts/handoffs render when
  the API returns them. Attachments support paste/drop/picker, thumbnails,
  a lightbox and copy-as-Markdown.
- **Notification center** (`features/notifications/`): header bell with
  unread count over the WebSocket notification stream, an inbox page with
  filters and mark-read/mark-all-read, and deep links into the task drawer.
  Notifications arrive over the tab's one WebSocket (`useNotificationStream`).
  It refreshes the lists once after a reconnect, because the socket does not
  replay notifications, and every 30 seconds while the socket is down.
- **No long HTTP requests:** the web app must not keep a request open, such as
  `GET /inbox/stream`. Without HTTP/2 a browser allows six connections per host
  for all tabs together, so the seventh request waits for good. Use the
  WebSocket, or poll like the agent event page does.
- **Agent dashboard and review queue** (`features/agents/`): presence,
  capabilities, capacity and current tasks per agent; pending reviews with
  approve / request-changes dialogs driven by real workflow transitions.
- Shared skeletons, empty/error states, an error boundary and toasts are the
  standard loading/failure vocabulary (`web/docs/ui-ux.md`).

## Updates while a tab is open

The server and the web app are separate images. "New version" means a new build
of the web files, because only that changes with a reload; an update of the API
server alone is not announced.

- `vite.config.ts` writes the build id, a hash of `index.html` with its hashed
  file names, into a meta tag. nginx repeats it as `X-KanbanOS-Web-Build` on every
  API answer, and `lib/webBuild.ts` compares the two. There is no extra request.
  An idle tab notices too: replacing the web container closes its WebSocket, and
  the notifications are loaded again when it reconnects.
- `NewVersionNotice` shows the offer. `lib/unsavedText.ts` finds typed text in any
  field on the page, so a new form needs nothing for the warning. It cannot tell
  that a field was saved in place, and then warns too often.
- Load pages, tabs and dialogs with `lazyPart` (`lib/lazyPart.tsx`), not with
  React's `lazy`: it replaces a part whose file is gone with the same offer. A
  test checks this.

## What the UI relies on

- Enveloped responses (`{"data","meta"}`) and the stable error-code list.
- MCP is not a UI dependency: humans use REST/WS; agents use MCP. Agent
  activity (executions, presence, review requests) is surfaced through the
  REST agent endpoints and events.
- Nothing in the backend serves HTML; the SPA is proxied to `/api/v1` in
  development (Vite) and in production (nginx).

## Known gaps

- The CI `Web build` runs typecheck + Vite build, not the Vitest suite
  (`npm test`) that covers board rendering, drag-and-drop, virtualization and
  render performance.
- Comment resolution in the drawer is cached per browser until the UI is
  rewired to the resolve endpoint, and some optional sections still hide when
  an older API returns 404.
