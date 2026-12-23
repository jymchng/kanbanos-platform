# Web performance budget

`web/performance-budget.json` records the CI ceilings for:

- **Bundle**: every Vite entry and lazy route chunk (raw and gzip), plus the
  total of all JS assets. Route pages in `src/App.tsx` are lazy imports, so
  each route gets its own chunk and its own budget line, keyed by its source
  module from the Vite manifest.
- **Render**: a smoke ceiling for mounting the board list with 100 rows,
  measured as the median of three runs in `src/test/renderBudget.test.tsx`.

## When CI fails

`npm run build` runs the bundle check right after Vite, so CI fails on any
route or total growth. The report prints actual vs limit for every row and
marks the ones over budget. If the growth is intentional:

```sh
cd web
npm run build
npm run budget:web:update     # rewrites only the bundle section
npm run budget:render:update  # rewrites only the render section
```

Commit `performance-budget.json` with the change that caused the growth, so
the diff shows the new sizes next to the code change. Do not raise a budget to
make an unrelated failure pass.

A new lazy route has no budget line until the update command runs; that is
intentional, so a new route cannot silently grow the bundle.

## Monotonic render budgets

Render budgets are smoke ceilings, not benchmarks. Regenerating them only
ever **raises** a recorded value: a run on faster hardware must not tighten a
ceiling recorded on slow CI and make the gate flake later. The policy lives in
`src/test/renderBudgetPolicy.ts` and is covered by its unit test.

To deliberately recalibrate downward, edit `performance-budget.json` by hand:
delete (or lower) the `render.<key>` entry, then run

```sh
npm run budget:render:update
```

on the machine class you want to be the reference. That re-records the
ceiling from the current measurement; the normal update path will not lower
it. Bundle budgets are separate and are updated with `npm run budget:web:update`.
