# Manual checklist -- `/agents` on mobile

The agent console is a dense operations page: a header of workspace controls and
two data tables (discoverable work, executions). On narrow screens the header
control row and the tables used to widen the app's scroll container.

The fix lets the header controls wrap, gives the tables the shared scroll
container, and stacks task/execution rows below `md` so the primary action
(Claim / Detail) stays visible.

## Setup

- Backend on `:8080`, then `npm run dev -- --host 127.0.0.1` in `web/`.
- Log in as `alice` / `password123` (demo seed).
- DevTools device toolbar at **320**, **375**, **390** and **1440** px.
- In the console: `document.documentElement.scrollWidth === window.innerWidth`
  and `document.querySelector("main").scrollWidth === main.clientWidth`.
- Screenshots: [`screenshots/agents-mobile/`](screenshots/agents-mobile/).

## Console header

- [ ] At 320px the title, "Signed in as ...", Event stream, Workspace selector,
      include assigned and Refresh are all visible; nothing is clipped.
- [ ] The workspace selector spans its own row on phones and returns to
      `w-52` from `sm` up.
- [ ] A long display name wraps instead of pushing the row wider.
- [ ] At 1440px the controls remain right-aligned on one line.

## Discover work / My executions

- [ ] With agent data (an agent identity, or intercepted API responses) each
      task is a stacked row below `md`: title, `#number`, type, state, version
      and a visible **Claim** button.
- [ ] Each execution is a stacked row below `md`: status badge, short id,
      task id, started timestamp and **Detail**.
- [ ] From `md` up the tables render; when narrower than their min-content they
      scroll inside the card, never the page.
- [ ] Only code blocks (`pre`) and table wrappers scroll horizontally.

## Execution drawer

- [ ] On a phone the execution drawer is full-width; its log list scrolls
      inside the drawer and the action buttons stay reachable.

## Regression

- [ ] Desktop 1440px keeps the two-column card grid at `xl`.
- [ ] `npm run build` passes with no TypeScript errors.
