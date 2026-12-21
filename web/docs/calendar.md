# Calendar view: manual checklist

The web app has no automated test runner, so this file is the manual test
checklist for the board calendar work (KOS-IMP-22). The CI `Web build` job
runs `npm ci && npm run build` (tsc + vite) as the type gate.

The calendar is a presentation of the cards already loaded by the board
snapshot. It groups cards by the local day of their `due_date`, keeps the
board's filters, and reschedules through `PUT /api/v1/tasks/{id}` with the
card's `expected_version`.

## Setup

1. Run the API (`make dev` or `docker compose up`) and the web app
   (`cd web && npm run dev`).
2. Sign in, open a board, and make sure it has cards with due dates spread
   over at least two months, plus one card without a due date.
3. In the Board Designer (or the board's configuration) `allowed_views`
   should include `kanban`, `list` and `calendar`; `default_view` can be any
   of them.

## View switching

- [ ] The toolbar shows a Board / List / Calendar switcher next to the card count.
- [ ] Only views allowed by the board's `allowed_views` appear (e.g. remove `calendar` and reload: no Calendar button).
- [ ] On load the board opens in `default_view` when it is allowed; otherwise the first allowed view.
- [ ] Switching views keeps the current filters and the card count.
- [ ] `?presentation=calendar` in the URL opens the calendar; `?presentation=list` opens the list; an unknown value falls back to the default.
- [ ] The List view groups cards by column, shows state/priority/assignees/due date, and opens the task drawer on click or Enter.
- [ ] The Board view still supports drag-and-drop, keyboard moves and WIP counters as before.

## Month and week navigation

- [ ] Month view shows a Monday-first six-week grid with the current month's title.
- [ ] Week view shows seven day columns with the range title (e.g. "Dec 21 – 27, 2026").
- [ ] Previous / Today / Next move by month in month view and by week in week view.
- [ ] Month / Week toggles keep the anchor date; `?span=week&date=YYYY-MM-DD` restores the same range after a reload.
- [ ] Days outside the anchor month are dimmed but still show their tasks and accept drops.

## Due dates and unscheduled tasks

- [ ] A card with a due date appears on that local calendar day, not on the neighbouring one (check a due date near midnight in your local timezone).
- [ ] Tasks with an overdue due date show in red.
- [ ] Priority is visible: chip left border (and dots in the phone month grid) use critical=red, high=amber, medium=sky, low=slate.
- [ ] Cards without a due date are listed in the Unscheduled tray with a count.
- [ ] The header badge shows `N scheduled · M unscheduled` for the filtered cards.
- [ ] When no card has a due date in range, the grid stays usable and a hint explains how to schedule one.

## Drag to reschedule (optimistic + rollback)

- [ ] Dragging a chip over a day highlights that day; the highlight clears on drag end or leave.
- [ ] Dropping a chip on another day moves it immediately (optimistic), keeping its time of day.
- [ ] Dropping a chip on its own day does nothing.
- [ ] Dragging an unscheduled chip onto a day schedules it at 09:00 local (or the preserved time when it had one).
- [ ] The change persists after the board snapshot refreshes, and a polite live region announces "#N moved to <date>".
- [ ] Force a failure (stop the API after the board loaded, or use a stale card version): the chip returns to its original day and an error toast explains why.
- [ ] A `concurrency_conflict` (409) also rolls back and shows the server message.
- [ ] While the request is in flight the moved chip is dimmed/pulsing and the calendar is `aria-busy`.
- [ ] The task drawer and the tasks table reflect the new due date after the update.

## Keyboard

- [ ] Tab reaches the calendar grid; only one day cell is in the tab order (roving tabindex).
- [ ] Left/Right arrows move between days; Up/Down move a week (month view) or to the previous/next week (week view).
- [ ] Home/End jump to the first/last day of the focused week.
- [ ] PageUp/PageDown change month and keep a sensible focused day.
- [ ] `t` jumps to today.
- [ ] In the phone month grid, Enter/Space selects a day and shows its agenda below the grid.
- [ ] Tab reaches each task chip; Enter opens the task drawer.
- [ ] On a focused chip, Alt+Right/Alt+Left move the due date one day and Alt+Down/Alt+Up one week (same optimistic/rollback behaviour).
- [ ] On a focused chip, Alt+Backspace clears the due date and the chip moves to Unscheduled.
- [ ] On an unscheduled chip, Alt+Right schedules it for today.
- [ ] After a rollback, focus stays on the chip and the error is announced assertively.
- [ ] The grid is exposed as a `grid` with day `gridcell`s whose accessible names include the full date and task count.

## Filters

- [ ] Search, type, priority, assignee and tag filters apply to the calendar and the Unscheduled tray alike.
- [ ] Filtering out a day's tasks leaves the day empty but still droppable.
- [ ] `+N more` / the agenda only lists filtered tasks.
- [ ] Clearing filters restores every card; the empty state offers "Clear filters" only when filters are active.

## Loading, empty and error states

- [ ] While the snapshot loads, a spinner is shown (no half-drawn grid).
- [ ] A snapshot failure shows "Board unavailable" with the API message.
- [ ] A board with no cards shows the "No tasks to show" empty state.
- [ ] A filtered-out board shows "No tasks to show" with a Clear filters action.
- [ ] A reschedule failure never leaves the chip on the wrong day.

## Responsive (phone widths, ~360-430px)

- [ ] The toolbar wraps without horizontal scrolling; the view switcher stays reachable.
- [ ] Month cells shrink to a compact layout: date, up to three priority dots and a count.
- [ ] Tapping a day shows the agenda with full-width chips; Close dismisses it.
- [ ] Week view stacks the seven days vertically and each day lists its chips.
- [ ] Chips, drop targets and the Unscheduled tray stay usable with touch-sized targets.
- [ ] No horizontal page scroll in either span.

## Known gaps

- The calendar is scoped to one board's snapshot; there is no cross-board or cross-workspace calendar yet.
- No time-of-day grid: due dates are placed on their day. Multi-day ranges use `start_date`/`due_date` but are not drawn as spans.
- No recurring tasks or external calendar sync.
- Month arrow keys clamp at the visible six-week grid; PageUp/PageDown is the way to cross months.
- The agenda duplicates chips that are also visible in a desktop day cell (same task, two focus stops).
- The list view keeps the board's column order; there is no sort control.
- Drag-and-drop uses HTML5 drag events, which touch browsers do not fire; on a phone, schedule tasks from the chip's keyboard shortcuts (hardware keyboard), the agenda, or a desktop browser.

## Data notes

- Cards come from `GET /api/v1/boards/{id}/snapshot` (`Card.due_date`, `Card.version`).
  Tasks whose workflow state is not projected by any column are not in the snapshot,
  so they do not appear in the calendar either.
- Grouping and rescheduling use the browser's local timezone: a due date near
  midnight can land on a different day for a viewer in another timezone.
- Rescheduling calls `PUT /api/v1/tasks/{id}` with `{due_date}` or `{clear_due_date: true}` plus
  `expected_version`; `due_date` must be an RFC 3339 instant, so the UI keeps the local time
  of day and sends `toISOString()`.
- Optimistic state is written into the React Query snapshot cache and restored on error;
  the snapshot, the task and the tasks list are invalidated afterwards.
- View selection lives in the URL (`presentation`, and for the calendar `span` and
  `date`); the saved-view id keeps using `view`. Saved board views still store only
  the filter payload, so they do not restore the active presentation.
- `allowed_views` values `list` and `table` both map to the List view; unsupported values are ignored.
