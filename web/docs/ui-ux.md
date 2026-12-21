# UI/UX manual checklist

No automated web test runner exists for the web app, so UI changes are verified
by hand. The CI `Web build` job (`npm ci && npm run build`, which includes
`tsc`) is the only automated gate; everything below is a manual pass.

Run the app with `cd web && npm ci && npm run dev`, sign in, and pick a
workspace.

## Shared UI states

- [ ] Skeletons render (no layout jump) while the task drawer, notification
      inbox and agent dashboard load.
- [ ] A failed request shows an inline error with a working **Try again**
      action instead of a blank surface.
- [ ] A render error inside a route is caught by the error boundary; **Try
      again** re-renders and **Reload page** recovers.
- [ ] Successful/failed actions raise a toast that auto-dismisses after ~5s and
      can be dismissed manually.
- [ ] Secondary text stays readable on `slate-950` (no `text-slate-600` on
      dark surfaces); focused controls keep a visible focus ring.

## KOS-IMP-10 - task detail drawer

Open a task from the board or the task list (right-hand drawer; full screen
below `sm`).

- [ ] Details tab shows state/priority badges, editable title and description,
      dates, workflow, board/node/parent, reporter/creator, estimate/actual,
      assignees, tags and attributes.
- [ ] Saving a title/description updates the drawer and the board. A stale
      version (edit the same task elsewhere first) surfaces a
      concurrency-conflict toast, not a silent failure.
- [ ] Workflow action buttons transition the task and refresh state + history.
- [ ] Thread tab lists comments oldest first, nests replies when the payload
      carries `parent_id`, and shows an empty state with a composer.
- [ ] **Reply** focuses the composer, shows "Replying to …", posts a quoted
      comment with the parent author in `mentions`, and cancels cleanly.
- [ ] **Resolve** collapses a comment (and its replies) with a Resolved badge;
      **Reopen** restores it. Resolution is stored per task in localStorage
      until the API exposes it.
- [ ] **Internal note** checkbox posts an internal comment and the badge shows.
- [ ] Activity tab merges transition history and comments newest-first, with
      actor names and relative timestamps.
- [ ] Review verdicts / handoffs sections appear only when the backend exposes
      `/tasks/{id}/reviews` and `/tasks/{id}/handoffs` (hidden on the current
      API's 404).
- [ ] Escape closes the drawer; the underlying page does not scroll.

## KOS-IMP-11 - notification center

- [ ] The header bell shows the unread count (capped at `99+`) and refreshes
      when a notification event arrives over the websocket.
- [ ] Bell popover: All/Unread filter, per-item **Mark read**, **Mark all
      read**, and **View all notifications**.
- [ ] `/notifications` inbox: status (all/unread/read), type, channel and text
      filters combine; **Clear** resets them; counts reflect the filter.
- [ ] Mark-all fans out over unread items and reports partial failures in a
      toast (the API has no bulk endpoint).
- [ ] A notification with `resource_type=task` deep-links to
      `/workspaces/{ws}/tasks?task={id}`, which opens the task drawer; closing
      the drawer removes the query param.
- [ ] Empty inbox, empty filter result and request error all render distinct
      states.

## KOS-IMP-12 - agent dashboard and review queue

- [ ] **Agent Dashboard** (`/workspaces/{ws}/agent-dashboard`) lists agent
      identities with presence (available/working/paused/offline), provider and
      model, capability badges (tooltips from the capability catalogue),
      capacity bar, running executions and current tasks.
- [ ] Clicking a current task opens the task drawer.
- [ ] An agent with no profile, no capabilities or no tasks still renders
      sensibly.
- [ ] **Review Queue** (`/workspaces/{ws}/review-queue`) collects cards from
      review-like board columns plus review-state tasks that are not on a
      board, without duplicates.
- [ ] **Approve** / **Request changes** open a dialog with ranked workflow
      transitions (suggested first), an optional note, and a guard/permission
      failure surfaced as a toast.
- [ ] When no transition is available the dialog explains it and offers
      **Open task**.
- [ ] Empty queue and load failure states render.
- [ ] Both routes stay usable at 375px width (rows wrap, actions remain
      tappable).

## API notes (updated after the backend merge)

The backend has since shipped the endpoints this UI was waiting on. The UI
wiring is not all updated yet:

- `POST /tasks/{id}/comments` now accepts `parent_comment_id`; the drawer
  still posts replies as quoted comments.
- `POST /tasks/{id}/comments/{commentId}/resolve|unresolve` exists;
  resolution in the drawer is still cached per browser in localStorage.
- `POST /inbox/read-all` exists; the notification center still fans out over
  unread items via `/notifications/{id}/read` and reports partial failures.
- `GET /tasks/{id}/reviews` and `/tasks/{id}/handoffs` exist; the drawer
  renders those sections when they return data and hides them on 404.
- The notification center reads `/notifications`; the recipient-scoped
  `/inbox` API (filters, counts) is available for a future rewiring.
