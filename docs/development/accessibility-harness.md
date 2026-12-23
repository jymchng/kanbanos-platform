# Accessibility regression harness

`web/src/test/a11y/a11yRegression.test.tsx` renders every route declared in
`web/src/App.tsx` plus the shared `Dialog`, `Drawer` and create-task dialog. It
records deterministic violations and compares them with
`web/src/test/a11y/a11y-baseline.json`.

## Run

```bash
cd web
npm run test:a11y
```

The harness intentionally does not run the rest of the Vitest suite.

## Rules

- **landmarks** - a route must expose at least one banner/navigation/main/
  contentinfo/complementary/region landmark.
- **accessible-name** - buttons, links, ARIA widgets and form controls must
  have a name from text, `aria-label`, `aria-labelledby`, a label, title or
  similar.
- **missing-label** - form controls need an explicit label or ARIA name; a
  placeholder alone is reported.
- **duplicate-id** - ids must be unique within the rendered document.
- **focus-initial / focus-trap / focus-restore** - dialogs must receive focus,
  wrap Tab from the last control to the first, and return focus to the opener
  when unmounted.
- **token-contrast** - the declared Reading Room ink/paper token pairs are
  checked against their minimum contrast ratios.

React-generated ids and UUIDs are normalized before comparison, so the
baseline is stable across runs.

## Update the baseline intentionally

Only after reviewing every new entry:

```bash
cd web
npm run test:a11y:update
git diff src/test/a11y/a11y-baseline.json
```

The update command rewrites the sorted baseline. A normal run fails when a
violation is not in that file.

## Scope and limits

The harness runs in jsdom with deterministic API mocks. It checks structure,
names, ids and focus behavior; it does not perform layout, pixel or full WCAG
auditing. Token contrast covers the declared ink/paper pairs, not every
Tailwind combination. Browser-only visual checks stay in the existing visual
regression suite.
