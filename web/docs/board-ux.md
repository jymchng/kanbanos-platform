# Board UX: drag-and-drop, keyboard moves, filters and saved views

The web app has no automated test runner, so this file is the manual test
checklist for the board UX work (KOS-IMP-08, KOS-IMP-09 and KOS-IMP-23). The CI
`Web build` job runs `npm ci && npm run build` (tsc + vite) as the type gate.
The saved-view scenarios live in [saved-views.md](saved-views.md).

## Setup

1. Run the API (`make dev` or `docker compose up`) and the web app (`cd web && npm run dev`).
2. Sign in and open a kanban board with cards in several columns.
3. Use a board whose workflow has more than one state per column or more than
   one transition into a column if you can, to exercise the move chooser.

## Drag and drop (KOS-IMP-08)

- [ ] Drag a card over another column: the column highlights; dropping moves the card.
- [ ] While dragging, the source card is dimmed; the highlight clears after drop or drag end.
- [ ] Drop a card on the column it already belongs to: nothing happens.
- [ ] Drop a card on a column with no valid workflow transition: an info toast appears, the card does not move.
- [ ] Drop a card on a column reachable by exactly one transition: the card moves immediately (optimistic), then stays after the board refreshes.
- [ ] Drop a card on a column reachable by several transitions: a chooser opens; picking one moves the card.
- [ ] Force a transition failure (e.g. stop the API after the board loaded, or drop into a column whose transition requires fields the card lacks): the card returns to its original column and an error toast explains why.
- [ ] WIP counters update optimistically after a move and settle to the server values.
- [ ] A transition made from the task drawer updates the board column through the WebSocket refresh.

## Keyboard accessibility (KOS-IMP-08)

- [ ] Tab reaches each card; the focused card shows a visible focus ring.
- [ ] Enter on a focused card opens the task drawer.
- [ ] `m` on a focused card opens the move menu; focus starts on the first option.
- [ ] Arrow Up/Down (and Left/Right) in the move menu cycle focus; Enter performs the move; Esc closes the menu.
- [ ] Right arrow on a focused card moves it to the next column when exactly one transition matches; left arrow moves it back.
- [ ] When several transitions match, the arrow key opens the move chooser instead of guessing.
- [ ] When no adjacent column can receive the card, an info toast is shown and nothing moves.
- [ ] A successful move is announced by the screen reader (polite live region); a failed move is announced by the error toast (assertive).
- [ ] After a keyboard move (or a failed one) focus returns to the moved card in its column.
- [ ] The card's accessible name includes its number, title and state.

## Filters and search (KOS-IMP-09)

- [ ] The search box filters by title, number, tag, type, priority, state and assignee name.
- [ ] The Filters button shows the number of active filter groups and expands/collapses the panel.
- [ ] Type, priority, assignee and tag chips toggle independently (`aria-pressed` reflects state).
- [ ] Multiple values inside one group are OR-ed; groups are AND-ed with each other and with the search text.
- [ ] The "Unassigned" assignee chip matches only cards without assignees.
- [ ] The header count shows `visible / total` while filters are active.
- [ ] Clearing all filters restores every card; "Clear filters" is disabled when nothing is active.
- [ ] Columns stay visible when they have no matching cards (they show "Drop cards here").
- [ ] When no card matches at all, the board area shows an empty state with a Clear filters action.

## Saved views (KOS-IMP-09, KOS-IMP-23)

Saved views have their own checklist in [saved-views.md](saved-views.md): save,
apply, rename, delete, share, default view, URL state and the
browser-storage fallback. In short: filtering the board and saving a named
view must restore the exact filter set later, and the Views menu must stay
usable and accessible in every state.

## Known gaps

- No focus trap in the move dialog (the existing Dialog primitive does not trap focus).
- Card order inside a column is not user-sortable; the API projection order is kept.

## Data notes

- The saved-view API is `GET/POST /api/v1/views`, `PUT/DELETE /api/v1/views/{id}`
  (see saved-views.md for the payload).
- Filter groups are AND-ed; values within a group are OR-ed.
