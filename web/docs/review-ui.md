# Review queue and handoff timeline: manual checklist

This covers the review queue page (`/workspaces/{ws}/review-queue`, also the
**Review queue** tab of agent operations) and the **Handoffs** tab in the task
drawer. The queue's keyboard/filter/bulk details are in
[`review-queue.md`](./review-queue.md); this checklist adds task context, bulk
selection and the handoff timeline.

Automated coverage: `web/src/features/agents/__tests__` (queue helpers,
keyboard flow, bulk verdicts, filters), `web/src/features/task/TaskDrawer.test.tsx`
(lazy drawer tabs) and `web/src/features/task/__tests__/handoffHelpers.test.ts`
(sorting, safe artifact links, party labels, draft validation). CI's `Web build`
job runs `npm run typecheck`, `npm run build` and `npm test`; everything below
is the manual pass for what needs a real browser.

## Setup

- Run the API and `cd web && npm run dev`, then sign in as a reviewer.
- Have at least three tasks waiting for review (in a review-like state or with
  a pending review request addressed to you), two on a board and one without a
  board.
- Have one task with at least two handoffs: one manual note with decisions,
  an artifact link and an open question, and one created by agent delegation.

## Review queue: task context

- [ ] Queue rows show the task number, title, state, type, priority, board
      name (when the task is on a board) and the requester with the request
      time for items requested from me.
- [ ] A review request for a task that is not on any board still appears, with
      its title, state and type from `/review-queue`.
- [ ] A task in a review column and a pending request for the same task are
      one row, not two, and the row is marked **requested from me**.

## Review queue: loading, empty and error

- [ ] With the queue request in flight and no board items, the page shows a
      skeleton instead of "Review queue is clear".
- [ ] Stopping the API (or forcing `/review-queue` to fail) with no board items
      shows the error state with **Try again**, not an empty queue.
- [ ] With no review work at all, the empty state explains both sources
      (review states and review requests).
- [ ] If the queue request fails but board review items exist, the rows stay
      and the inline warning offers **Retry**.

## Review queue: approve / request changes

- [ ] **Approve** opens the dialog with an optional summary and the suggested
      workflow move preselected.
- [ ] **Request changes** keeps the submit button disabled until a summary is
      entered, and the API rejects an empty summary.
- [ ] The verdict is recorded even when the selected workflow move fails
      (guard or permission); the toast says the verdict was saved and the task
      did not move.
- [ ] After a verdict the queue row refreshes or disappears and the task's
      review section shows the new status and summary.

## Review queue: bulk selection

- [ ] Individual checkboxes select rows; the sticky bar shows the count and
      **Apply verdict…** opens one dialog with one verdict and one shared
      summary.
- [ ] **Select all visible** selects only the filtered rows; unchecking clears
      them. With a partial selection the box shows the indeterminate state.
- [ ] Changing filters keeps already-selected rows selected (the count does
      not silently drop), and **Clear** empties the selection.
- [ ] Request changes in the bulk dialog requires the shared summary.
- [ ] A partial failure keeps the failed rows selected, lists their errors and
      offers **Retry N failed**; already-applied rows are not retried.
- [ ] A full success closes the dialog and clears the selection.

## Handoff timeline (task drawer)

- [ ] Opening a task and switching to **Handoffs** loads the timeline lazily:
      no handoff request is made until the tab is opened.
- [ ] While loading, the tab shows skeleton rows; on failure it shows an error
      with **Try again**; a task without handoffs shows the empty state.
- [ ] Each entry shows the source (manual note or agent delegation), the task
      state at handoff time, the relative time, and **from/to** with both the
      identity name and the role.
- [ ] The summary is readable in full, decisions are a list, artifact links
      are clickable only when they are http(s) URLs (PR refs and paths stay
      text), and open questions are visually distinct.
- [ ] Entries are newest first and the timeline rail/dots line up at desktop
      and phone widths.
- [ ] An artifact link opens in a new tab without giving the page
      `window.opener`, and a `javascript:` value is never rendered as a link.

## Recording a handoff

- [ ] **Record handoff** opens the form; submitting with a blank summary is
      blocked with an inline message.
- [ ] From/to role, summary, decisions, artifact links and open questions
      (one per line) are sent to `POST /tasks/{id}/handoffs`; blank optional
      fields are omitted.
- [ ] On success the form closes, a toast confirms it and the new entry is at
      the top of the timeline without a manual reload.
- [ ] On failure the toast shows the API error and the draft is kept.
- [ ] Cancel closes the form without writing anything.

## Presentation and accessibility

- [ ] At 375px the queue rows and handoff entries wrap without horizontal
      scrolling and every action stays reachable.
- [ ] Tabbing reaches the filters, select-all, rows and row actions in a
      sensible order; the roving row focus ring stays visible.
- [ ] Selection count and verdict results are announced (live region), and
      dialogs keep their labels and focus return.
- [ ] At 200% zoom and in the dark theme, badges, role labels, open questions
      and link text stay readable with sufficient contrast.
