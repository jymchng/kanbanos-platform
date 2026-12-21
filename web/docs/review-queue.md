# Review queue: keyboard shortcuts and manual test checklist

The review queue lives at `/workspaces/{ws}/review-queue` (also the **Review
queue** tab of the agent operations page). KOS-NEXT-5 made it keyboard-first
and batch-friendly.

Automated coverage lives in `web/src/features/agents/__tests__` (filter/store
helpers, queue keyboard navigation, bulk verdict success and partial failure,
saved filters, deep links) and `web/src/features/notifications/__tests__`
(review deep links); run it with `cd web && npm test`. The CI `Web build` job
(`npm ci && npm run build`, i.e. `tsc` + Vite) is the type gate. The scenarios
below are the manual pass for behaviour that needs a real browser.

## Shortcuts

Shortcuts are ignored while a dialog is open, while a text field has focus and
when a modifier key (Ctrl/Cmd/Alt) is held.

| Key | Action |
| --- | --- |
| `j` / `↓` | Focus the next queue item |
| `k` / `↑` | Focus the previous queue item |
| `a` | Open the approve dialog for the focused item |
| `r` | Open the request-changes dialog for the focused item |
| `x` | Select / deselect the focused item |
| `b` | Open the bulk-verdict dialog (needs a selection) |
| `/` | Focus the filter input |
| `Enter` | Open the focused task in the drawer |
| `Esc` | Clear the selection, then the notification deep-link highlight; in a text field it blurs |
| `⌘/Ctrl + Enter` | Submit the approve / request-changes / bulk dialog |

The focused row carries a visible inset ring; the list uses a roving
`tabindex` so `Tab` does not walk every row.

## Manual checklist

Setup: run the API and `cd web && npm run dev`, sign in as a reviewer, and have
at least three tasks in a review-like state (or with pending review requests).

### Navigation and focus

- [ ] The first row is focused when the queue opens; `j`/`k` and `↓`/`↑` move
      the ring one row at a time and stop at the ends.
- [ ] `Tab` leaves the list instead of visiting every row.
- [ ] `Enter` opens the task drawer; closing it returns focus to the row.
- [ ] `a` and `r` open their dialogs, and the letter is **not** typed into the
      summary field. `Esc` closes the dialog and returns focus to the row
      (the dialog never traps `Tab`).

### Verdicts

- [ ] Approve records the verdict with an optional summary; the toast confirms
      it and the task row refreshes.
- [ ] Request changes keeps the submit button disabled until a summary is
      entered, and the API rejects an empty summary.
- [ ] The optional workflow move defaults to the suggested transition; **Do
      not move the task** only records the verdict.
- [ ] If the verdict succeeds but the move fails (guard/permission), the toast
      says the verdict was saved and the task did not move.

### Bulk verdicts

- [ ] `x` toggles selection; the sticky bar shows the count and `b` opens the
      bulk dialog with one verdict choice and one shared summary.
- [ ] The shared summary is required for request changes.
- [ ] Applying fans out one `POST /tasks/{id}/review-verdicts` per selected
      task; every task's review row stores the same summary.
- [ ] A partial failure keeps the failed tasks selected, lists their errors in
      the dialog, and offers **Retry N failed**; already-applied tasks are not
      retried.
- [ ] A full success clears the selection and closes the dialog.

### Filters and saved filters

- [ ] Text, state, priority and **Requested from me** combine (AND across
      groups); the footer shows `visible of total`.
- [ ] The quick filter shows only items whose pending review request is
      addressed to the signed-in identity (count in the button).
- [ ] **Save filter** stores a named preset; applying it restores every field.
- [ ] Reloading the page restores the last filter set and the saved presets.
- [ ] Presets are per identity: signing in as another user shows none of them
      (localStorage key `kanbanos_review_filters:{identityId}`).
- [ ] Deleting the active preset removes it from the list.
- [ ] **Clear filters** resets everything and the empty-filter state offers the
      same action.
- [ ] With no matching items the list shows an empty state, not a blank card.

### Notification deep links

- [ ] A review/approval notification (`type` contains `review` or `approval`)
      with `resource_type=task` links to
      `/workspaces/{ws}/review-queue?task={taskId}`, labelled **Open review
      queue**.
- [ ] Opening it focuses and highlights that queue item (filters reset if they
      hid it); `Esc` clears the highlight.
- [ ] Non-review task notifications still deep-link to
      `/workspaces/{ws}/tasks?task={id}`.

### Presentation

- [ ] Rows wrap at 375px and all actions remain reachable.
- [ ] Focus rings, selected rows, the requested-from-me badge and dialog text
      stay readable in the dark theme and at 200% zoom.
