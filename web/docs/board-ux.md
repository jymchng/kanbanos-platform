# Board UX: drag-and-drop, keyboard moves, filters and saved views

The web app has no automated test runner, so this file is the manual test
checklist for the board UX work (KOS-IMP-08 and KOS-IMP-09). The CI `Web build`
job runs `npm ci && npm run build` (tsc + vite) as the type gate.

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

## Saved views (KOS-IMP-09)

- [ ] With filters set, type a name and press Enter (or Save view): a success toast appears and the view shows in the saved-view select.
- [ ] Selecting a saved view applies its filters exactly (including text, type, priority, assignee, tag).
- [ ] Changing any filter after loading a view clears the selection (the view itself is unchanged).
- [ ] The delete button next to the select removes the selected view after confirmation-free deletion and a success toast.
- [ ] Saved views survive a page reload (stored through `GET/POST/DELETE /views` on the account).
- [ ] With the views API unavailable (e.g. block `/api/v1/views` in devtools), the same save/load/delete flow works from `localStorage` and the panel says views are kept in this browser.
- [ ] Views are scoped per board: a view saved on one board does not appear on another.
- [ ] A malformed/legacy view config does not crash the board (filters fall back to empty).

## Known gaps

- No focus trap in the move dialog (the existing Dialog primitive does not trap focus).
- Card order inside a column is not user-sortable; the API projection order is kept.
- Saved views are per identity and board (owner-scoped), not shareable from this UI.

## Data notes

- The saved-view API is `GET/POST /api/v1/views` and `DELETE /api/v1/views/{id}`.
  The server's `SaveViewInput` stores the filter payload in `config`
  (`{version: 1, filters: {...}}`); `filters` in the OpenAPI document is stale.
  `view_type` is sent as `board` and `sharing` as `private`.
- The localStorage fallback uses the key `kanbanos_board_views:<boardId>` and
  is only used when the views API request fails.
- Filter groups are AND-ed; values within a group are OR-ed.

## Header workspace dropdown is not clipped

**Symptom.** The workspace name in the header select (for example
"Engineering") was cut off at the bottom.

**How to check.** Sign in, open any workspace, and look at the workspace
select in the header. The text must sit clear of the bottom border, and the
control must keep its 36px height:

```js
const s = document.querySelector('select[aria-label="Workspace"]');
const cs = getComputedStyle(s);
const contentHeight = s.clientHeight - parseFloat(cs.paddingTop) - parseFloat(cs.paddingBottom);
// must hold: contentHeight >= parseFloat(cs.lineHeight)
```

**Root cause.** `@tailwindcss/forms` gives native selects `8px` vertical
padding, and `text-sm` sets a `20px` line box. The shared `Select` also set a
fixed `h-9` (36px, border-box), so the usable content box was
`36 - 2 border - 16 padding = 18px` for a 20px line -- the line box
overflowed and descenders were clipped. The same base class list also had a
`w-full` that beat caller widths such as `w-56`, because `cn()` concatenates
classes and Tailwind emits `w-full` after the numeric width scale.

**Fix.** `web/src/components/ui/Select.tsx` uses `min-h-[36px]` with explicit
`py-1.5`, `leading-5` and `pr-8` (room for the forms-plugin chevron), and
omits the default `w-full` when the caller passes a width utility. The
control renders at the same 36px height with a 22px content box.

**Evidence.** `docs/header-dropdown/`:

| File | What it shows |
|------|----------------|
| `before-desktop-select.png` | 8x zoom before: text tight against the bottom border |
| `after-desktop-select.png` | 8x zoom after: text clear of the border |
| `after-desktop-header.png` | Header at 1440x900 after the fix |
| `after-mobile-header.png` | Header at 390x844 after the fix (select shrinks, no overflow) |

**Measured.** Before: content box 18px, line-height 20px, select width 959px
(`w-full` won over `w-56`). After: content box 22px, line-height 20px, select
width 224px on desktop and 128px at 390px with no horizontal scroll.

## New board dialog

Visible only to identities whose memberships carry a role with the
`configure` permission (derived from `GET /me` + `GET /roles`, matching the
backend policy check on `POST /boards`). It opens from "Boards + New" in the
sidebar and from the Board Designer. Creating a board adds it to the sidebar
immediately and navigates to it with a confirmation toast.
