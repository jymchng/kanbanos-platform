# Board performance: virtualization and card memoization

Follow-up to the board state work in #29, tracked as board task #54. The goal
was to keep the board responsive on large datasets (500+ cards) after the
empty/loading/error state components made every update more expensive.

## What changed

- **Memoized cards with stable props.** `BoardCard` is wrapped in `memo` and
  receives a stable `nameById` map instead of a freshly built array of names.
  The board's event callbacks are stable (`useCallback`, or `useEvent` for
  handlers that need the latest state), so a card only re-renders when its own
  data, drag state or assignee map changes.
- **Windowed columns.** `VirtualizedCardList` renders only the cards that
  intersect the column viewport plus an overscan window. Heights are measured
  with `ResizeObserver` (variable-height cards are supported), offsets are
  prefix sums with a binary search on scroll, and the focused card stays
  mounted when it scrolls out of view so keyboard focus is never lost.
  Columns with 24 or fewer cards render in full.
- **Narrower board updates.** Websocket `task.*`/`board.*` bursts are coalesced
  into one snapshot invalidation (200 ms), filtered column objects keep their
  identity when no card was filtered out, and the toast queue serializes
  notifications instead of replacing the visible one on every event.
- **Lazy drawer and timeline.** The task drawer mounts only when a card is
  opened, and the activity timeline is a lazily imported chunk that mounts on
  its tab (its history query is disabled until then).

## Repeatable benchmark

```bash
cd web
npm run bench:board   # vitest run src/features/board/__tests__/boardPerformance.test.tsx
```

The benchmark builds a deterministic 500-card board (5 columns x 100 cards)
and renders it twice: once with the pre-optimization wiring (full list, inline
props) and once with the optimized wiring (windowed columns, memoized cards).
It measures React `Profiler` `actualDuration` per commit and counts real card
renders through the dev-only counters in `src/lib/renderStats.ts`.

Deterministic assertions (these are the gate, not the timings):

- 500 cards mounted in the before scenario, fewer than 100 in the after
  scenario (50 with the default 600 px test viewport).
- One changed card re-renders all 500 cards before, at most 2 after.

Timing assertions are relative (`after < before`) on the same machine and
dataset, because absolute commit times vary with hardware and load. Update
timings are the median of three single-card updates.

## Results

Measured on the CI-class Linux sandbox, React 18 development build, jsdom.
One representative run:

| Metric | Before (`origin/main` @ 1ec619c) | After |
| --- | --- | --- |
| Cards in the DOM | 500 | 50 |
| Mount commit | 8.31 s | 1.40 s |
| Update commit (median of 3) | 2.31 s | 4.1 ms |
| Card renders per update | 500 | 1 |

Timings vary between runs (mount 0.4-2.8 s and update 4-121 ms were observed
for the after scenario on the same machine), but the card/DOM counts are
deterministic and the update cost is consistently one to three orders of
magnitude lower.

## Manual checks

The behavior that virtualization must not regress is covered by the existing
manual checklists ([board-ux.md](board-ux.md)) plus the automated tests:

- `BoardCard.test.tsx`: unrelated card updates do not re-render a card; the
  Enter / M / ArrowLeft / ArrowRight shortcuts still fire.
- `VirtualizedCardList.test.tsx`: only the window is mounted, scrolling moves
  it, a focused card stays mounted when scrolled away, list semantics are
  exposed.
- `BoardDragAndDrop.test.tsx`: drag start, column drag-over and drop still
  deliver the card id and target column.
