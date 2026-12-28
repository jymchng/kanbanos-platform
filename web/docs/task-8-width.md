# Manual checklist -- long card content on narrow screens (KOS-FIX-1, task #8)

Cards hold CI notes, URLs, hashes, code spans and log tables. Long, unbroken
runs of text used to widen the drawer's scroll area (the drawer body scrolled
sideways, clipping the right edge of the content) and the board card header
(#8's badges and menu ran past the card edge at every viewport, because the
column width is fixed).

The fix breaks long words at the source instead of hiding them:

- `break-words` + `overflow-wrap: anywhere` on card title/description,
  comment bodies, activity details, review and handoff notes;
- `break-words` on board card title and cancel reason, and a wrapping badge
  row (`min-w-0 flex-wrap` with `items-start`) so badges and the card menu
  stay inside the card;
- `min-w-0` on the drawer body and on attribute keys/values.

Code blocks and tables are not rendered as elements (descriptions and comments
are plain text with `whitespace-pre-wrap`), so they wrap as prose rather than
getting a horizontal scroller.

## Setup

- Backend on `:8080`, then `npm run dev -- --host 127.0.0.1` in `web/`.
- Log in as `alice` / `password123` (demo seed).
- DevTools device toolbar at **320**, **375**, **390** and **1440** px.
- In the console:
  `document.documentElement.scrollWidth === window.innerWidth` and, with the
  drawer open, `document.querySelector('[role="dialog"] > div:last-child')`
  has `scrollWidth === clientWidth`.
- Screenshots: [`screenshots/task-8-width/`](screenshots/task-8-width/).

Task #8 no longer exists as a task after the board was reseeded (KOS-IMP-01 is
now #17), so the reproduction used the real card that still overflows
(**#106**, whose description contains a 65-character box-drawing line) and the
board card **#8** (`agent_execution`, cancelled). The CI-note payload (long
URLs, code spans, a 64-char hash, base64, a markdown table and a shell block)
was injected into #17's detail and comment responses with Playwright route
interception, so no board data was changed.

## Measurements (drawer body, content width)

| card | viewport | before | after |
| --- | --- | --- | --- |
| #106 details | 320 | 309 / 573 | 309 / 309 |
| #106 details | 375 | 364 / 573 | 364 / 364 |
| #106 details | 390 | 379 / 573 | 379 / 379 |
| #106 details | 1440 | 661 / 661 | 661 / 661 |
| #8 board card | 390 | 242 / 294 | 242 / 242 |
| #8 board card | 1440 | 258 / 294 | 258 / 258 |

(`clientWidth / scrollWidth`; equal means no horizontal overflow.)

## Drawer

- [ ] At 320/375/390 px a card with a very long unbroken line (box drawing,
      hash, base64, URL without spaces) wraps inside the drawer; no horizontal
      scrollbar appears in the drawer body.
- [ ] Title, description, cancelled reason, review notes and handoff notes
      wrap; nothing runs under the close button or past the right edge.
- [ ] Comments tab: comment bodies (including the resolved-comment expansion)
      wrap.
- [ ] Activity tab: timeline details wrap.
- [ ] Attributes with long keys/values stay inside their rows.
- [ ] Edit modes (click Title / Description at 320 px): the input, Save and
      Cancel stay on one row and the drawer does not widen.
- [ ] At 1440 px the drawer keeps its `max-w-2xl` width and the layout is
      unchanged.

## Board card

- [ ] At 320/375/390/1440 px card #8 shows `#8`, the type, priority,
      cancelled badge and the `...` menu, all inside the card border (badges
      wrap to a second line when needed).
- [ ] A card with a long unbroken title wraps to at most three lines
      (`line-clamp-3`) instead of overflowing.
- [ ] A cancelled card's reason wraps to at most two lines.
- [ ] The board still scrolls horizontally between columns inside its own
      scroller; the page itself does not scroll sideways.

## Task list

- [ ] The task list page never scrolls horizontally at 320/375/390 px
      (`documentElement.scrollWidth === innerWidth`).
- [ ] The table scrolls inside its card container (the `#` and Title columns
      are visible first); this is intentional for a seven-column table.
- [ ] Desktop 1440 px shows all columns as before.

## Keyboard / screen reader (not screenshot-able)

- [ ] Tab order reaches the drawer close button, tabs, Title/Description
      edit buttons and workflow actions at 320 px.
- [ ] Enter/Space still opens a board card and a task list row.
- [ ] The card's accessible name (`Task #N: title. state.`) is unchanged.
- [ ] Zoom to 200% at 390 px: text wraps, no horizontal page scroll.

## Empty / error states

- [ ] A task with no description shows "Click to add a description".
- [ ] A comment thread with no comments shows the empty state.
- [ ] With the API stopped, the drawer error state fits at 320 px.

## Regression

- [ ] `npm run build` passes in CI (the `Web build` job is the gate; not run
      locally per the CI-only testing rule).
- [ ] No visual change at 1440 px beyond badge wrapping on the overflowing
      card.

## Gaps

- The exact card #8 content from the original report is gone (reseeded board),
  so the reproduction relies on #106 plus injected CI-note content.
- Screenshots cover Chromium at 390 and 1440 (and 320 for the drawer); Firefox
  and Safari were not captured.
- The task list table is still horizontally scrollable by design; making it a
  stacked list on phones was not part of this fix.
