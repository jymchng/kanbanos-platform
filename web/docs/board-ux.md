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
- [ ] O on a focused card opens the task drawer; Enter edits its title.
- [ ] `m` on a focused card opens the move menu; focus starts on the first option.
- [ ] Arrow Up/Down (and Left/Right) in the move menu cycle focus; Enter performs the move; Esc closes the menu.
- [ ] Right arrow on a focused card moves it to the next column when exactly one transition matches; left arrow moves it back.
- [ ] When several transitions match, the arrow key opens the move chooser instead of guessing.
- [ ] When no adjacent column can receive the card, an info toast is shown and nothing moves.
- [ ] A successful move is announced by the screen reader (polite live region); a failed move is announced by the error toast (assertive).
- [ ] After a keyboard move (or a failed one) focus returns to the moved card in its column.
- [ ] The card's accessible name includes its number, title and state.

## Everyday shortcuts (card #413)

- [ ] After creating a card a message offers Open; for a card that waits in triage and has a board also Put on board, which makes it appear on the board.
- [ ] Open keeps the board or task list the user is on, with its filters.
- [ ] Ctrl K finds a card that was never opened, by number (`12`, `#12`) and by part of its title; Enter opens it.
- [ ] A failed card search shows an error with Retry, not "Nothing found".
- [ ] The "..." menu of a card has Open, Move, Assign and Cancel card. Closing the dialog of Assign or Cancel returns focus to the menu button.
- [ ] On a phone, Move in that menu moves the card (dragging needs a mouse).

- [ ] The card panel shows the moves above the tabs; they stay visible on every tab.
- [ ] In the triage inbox, Accept on a card decides without a dialog and the focus moves to the next card.
- [ ] Duplicate in the triage inbox finds the original by number or title and never offers the card itself.
- [ ] At 390 px the triage inbox shows full card titles, with the buttons below them.

## Detours (card #484)

- [ ] "Assign to…" in the selection bar searches all members, also those without a card on the board, and says when the person cannot see a card.
- [ ] Closing a card as a duplicate finds the original by number or title, on every way to close a card.
- [ ] At 390 px the first card stays visible while the filter panel is open; the panel scrolls.
- [ ] After a comment is posted by keyboard, the focus is in the comment field. After a tap no on-screen keyboard opens.
- [ ] The card panel changes priority and due date with one Save; an edit conflict offers to re-apply them.
- [ ] No part of an id is shown in the card panel or in the triage inbox: board, hierarchy node, parent, original, watchers, worklog authors and "Changed by" have names.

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

## Header workspace dropdown is not clipped

**Symptom.** The workspace name in the header select (for example
"Engineering") was cut off at the bottom.

**How to check.** Sign in, open any workspace, and look at the workspace
select in the header. The text must sit clear of the bottom border (watch
the descender of the "g" in "Engineering") and the control must keep its
design-system height (32px after the Reading Room redesign):

```js
const s = document.querySelector('select[aria-label="Workspace"]');
const cs = getComputedStyle(s);
const contentHeight = s.clientHeight - parseFloat(cs.paddingTop) - parseFloat(cs.paddingBottom);
// must hold: contentHeight >= parseFloat(cs.lineHeight)
```

**Root cause.** `@tailwindcss/forms` gives native selects `8px` vertical
padding, and `text-sm` sets a `20px` line box. The shared `Select` also set a
fixed height (`h-9`, then `h-8` in the Reading Room redesign, border-box), so
the usable content box was `32 - 2 border - 16 padding = 14px` for a 20px
line -- the line box overflowed and descenders were clipped. The same base
class list also had a `w-full` that beat caller widths such as `w-56`,
because `cn()` concatenates classes and Tailwind emits `w-full` after the
numeric width scale.

**Fix.** `web/src/components/ui/Select.tsx` uses `min-h-[32px]` with explicit
`py-1`, `leading-5` and `pr-8` (room for the forms-plugin chevron), and omits
the default `w-full` when the caller passes a width utility. The control
keeps the 32px design-system height with a 22px content box.

**Evidence.** `docs/header-dropdown/`:

| File | What it shows |
|------|----------------|
| `before-desktop-select.png` | 8x zoom before: text tight against the bottom border |
| `after-desktop-select.png` | 8x zoom after: text clear of the border |
| `after-desktop-header.png` | Header at 1440x900 after the fix |
| `after-mobile-header.png` | Header at 390x844 after the fix (select shrinks, no overflow) |

**Measured** (headless Chromium, 1440x900, after the Reading Room redesign).
Before: content box 14px, line-height 20px, select width 224px. After:
content box 22px, line-height 20px, select width 224px on desktop and 240px
at 390x844 with no horizontal scroll.

## New board dialog

Visible only to identities whose memberships carry a role with the
`configure` permission (derived from `GET /me` + `GET /roles`, matching the
backend policy check on `POST /boards`). It opens from "Boards + New" in the
sidebar and from the Board Designer. Creating a board adds it to the sidebar
immediately and navigates to it with a confirmation toast.
