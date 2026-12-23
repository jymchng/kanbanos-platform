# Web performance audit

Audited from main at `59cb7be` (December 2026) with the production Vite build,
the 500-card board render benchmark, and the board read benchmark guard.

## Measurements

### Bundle

| Chunk | Before | After |
|---|---:|---:|
| `BoardPage` raw | 180.29 kB | 139.95 kB |
| `BoardPage` gzip | 52.37 kB | 40.46 kB |
| `DependencyGraphView` lazy | in BoardPage | 37.70 kB (12.33 kB gzip) |
| `WorkloadView` lazy | in BoardPage | 4.37 kB (1.83 kB gzip) |
| entry `index` | 329.75 kB | 329.76 kB |

The initial board route now parses ~40 kB gzip instead of ~52 kB; the graph and
workload views load only when selected.

### Board render (500 cards, 5 columns)

| Wiring | Mount | DOM cards | Update | Card renders |
|---|---:|---:|---:|---:|
| Full list, inline props | 296-327 ms | 500 | 66-80 ms | 500 |
| Virtualized + memoized | 32-54 ms | 50 | 1.3-2.0 ms | 1 |

Timings vary with machine load; the structural numbers (50 mounted cards, one
card render per update) are stable. The audit added one focused test for the
intent-prefetch path rather than weakening the timing assertions.

### Board reads (500-card fixture)

| Path | Queries | Time |
|---|---:|---:|
| snapshot | 6 | 10.31 ms |
| list | 2 | 2.03 ms |
| cursor | 2 | 1.88 ms |
| activity | 2 | 10.33 ms |
| dependencies | 1 | 0.97 ms |
| comments | 1 | 0.57 ms |
| identities | 2 | 0.58 ms |

No backend read-path changes were made in this audit; the recorded query
ceilings remain the regression contract.

## Implemented improvements

1. **Lazy-load the dependency graph view.** It is a large, occasional view;
   moving it behind `React.lazy` cut the board route by ~12 kB gzip.
2. **Lazy-load the workload view.** It is another occasional projection and
   now has its own 1.83 kB gzip chunk.
3. **Make card intent prefetch stable.** `BoardCard` now receives a card id and
   calls a stable board-level callback, instead of creating a fresh closure per
   card on every board render. This lets the memoized card skip unrelated
   board updates.

## Follow-ups

- Lazy-load the calendar and swimlane presentations the same way if their
  chunks grow.
- Consider moving the graph dependency payload out of the default snapshot so
  ordinary board reads do not pay for it.
