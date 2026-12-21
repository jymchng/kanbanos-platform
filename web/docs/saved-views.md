# Saved views: manual test checklist

Saved views keep a board filter set under a name. This file is the manual test
checklist for the saved-view UI (KOS-IMP-23). The web app has no automated test
runner, so the CI `Web build` job (`npm ci && npm run build`, i.e. tsc + vite)
is the type gate and the scenarios below are checked by hand.

## Setup

1. Run the API (`make dev` or `docker compose up`) and the web app
   (`cd web && npm run dev`).
2. Sign in and open a kanban board with cards in several columns.
3. Set a few filters (search text, a type, a priority, an assignee, a tag) so a
   saved view has something to restore.
4. Have a second identity on the same tenant/workspace (or a second browser
   profile) to check sharing and owner scoping.

## Switcher

- [ ] The **Views** button sits next to **Filters**; it opens a panel and
      `aria-expanded` flips.
- [ ] Opening the panel moves focus into it; `Escape` closes it and returns
      focus to the Views button.
- [ ] Clicking outside the panel closes it.
- [ ] The trigger shows the active view's name; with no active view it shows
      the number of active filter groups.
- [ ] Views are grouped into **My views** and **Shared with me**.
- [ ] On a narrow window (or 200% zoom) the toolbar wraps and the panel stays
      inside the viewport without horizontal scrolling.
- [ ] Each row is reachable by Tab and activates with Enter/Space; the applied
      row is marked (`aria-pressed`) and labelled "applied".
- [ ] The panel shows a loading state while `/views` is in flight.
- [ ] It shows an empty hint when the board has no saved views.
- [ ] When `/views` fails it shows an alert with **Retry**, and the panel keeps
      working with views from this browser (badge reads "This browser").

## Save

- [ ] With filters set, open Views -> **Save current filters as view…**, type a
      name and submit: a success toast appears and the view is listed.
- [ ] The save button is disabled for an empty/whitespace name.
- [ ] Pressing Enter in the name field submits; Cancel/Escape discards.
- [ ] The name is capped at 120 characters (`maxlength`), matching the API.
- [ ] Saving the same filters under two different names creates two views.

## Apply and shareable URLs

- [ ] Applying a view restores text, type, priority, assignee and tag filters
      exactly.
- [ ] The URL carries `view`, `q`, `type`, `priority`, `assignee` and `tag`
      parameters (repeated params for lists).
- [ ] Changing any filter after applying a view clears the selection but keeps
      the filters; the view itself is unchanged.
- [ ] Clicking the applied row again detaches the view and keeps the filters.
- [ ] Reloading the page restores the same view and filters from the URL.
- [ ] Copying the URL into a new tab (same identity) restores the same state.
- [ ] A URL with `?view=<id>` but no filter params applies that view's filters.
- [ ] Browser back/forward moves between the recorded board URLs.
- [ ] **Copy link to this view** copies the current state; pasting it restores
      it.
- [ ] A malformed/legacy view config or unknown filter values do not crash the
      board (filters fall back to empty / unknown values stay visible as chips).

## Rename, delete, share

- [ ] **Rename** (pencil) opens a dialog prefilled with the current name; saving
      updates the row and the trigger, and shows a success toast.
- [ ] Renaming to an empty name is blocked; Cancel keeps the old name.
- [ ] **Delete** (trash) asks for confirmation; confirming removes the view and
      shows a success toast.
- [ ] Deleting the applied view clears the selection but keeps its filters;
      deleting the default view clears the default.
- [ ] The **share** (globe) action on a private view switches it to workspace
      sharing; the row shows a "Shared" badge and the icon becomes a lock.
- [ ] Clicking the lock makes the view private again.
- [ ] A view shared by another identity appears under **Shared with me** with a
      "Shared" badge and no rename/delete/share actions.
- [ ] The owner still sees and can edit the shared view.
- [ ] Views are scoped per board: a view saved on one board does not appear on
      another.

## Default view per board

- [ ] The star marks a view as the board default; the row shows a "Default"
      badge and the star is pressed (`aria-pressed`).
- [ ] Opening the board without `view`/filter params in the URL applies the
      default view automatically.
- [ ] Opening a URL that carries state does **not** override it with the
      default.
- [ ] Clicking the star on the default view clears it; a toast confirms.
- [ ] The default survives a reload of the same board and does not leak to
      another board.
- [ ] Deleting the default view clears the stored default.

## Sharing and owner scoping

- [ ] `GET /views` only returns the caller's views plus views shared with
      `workspace`/`tenant`; another identity's private views never appear.
- [ ] `PUT /views/{id}` by a non-owner returns `404 not_found` and does not
      change the view.
- [ ] `DELETE /views/{id}` by a non-owner returns `404 not_found` and leaves
      the view in place; the UI only offers delete for views you own.

## Accessibility

- [ ] Every icon action has an accessible name that includes the view name
      (`aria-label`/`title`).
- [ ] Dialogs set `role="dialog"`, `aria-modal`, a title reference, move focus
      to the first field, and return focus to the opener on close.
- [ ] `Escape` closes the panel and each dialog; the toast/live region announces
      save/rename/delete results.
- [ ] Focus rings are visible on the trigger, rows, icon actions and dialog
      buttons.
- [ ] The layout works with no pointer: all actions are reachable and usable
      from the keyboard.

## Known gaps

- No focus trap inside dialogs (the shared Dialog primitive does not trap Tab).
- Default view is a browser-local preference (`localStorage`), because the
  saved-view API has no default flag; it does not follow the identity to
  another browser.
- Sharing is limited to private/workspace from this UI; `users`, `team` and
  `tenant` scopes are API-only.
- No realtime refresh of the view list when another tab changes it (the list
  refreshes after this tab writes, or on reload/retry).

## Data notes

- Endpoints: `GET/POST /api/v1/views`, `PUT/DELETE /api/v1/views/{id}`.
- The filter payload lives in `config`: `{version: 1, filters: {text,
  typeKeys, priorities, assigneeIds, tags}}`; `view_type` is `board` and new
  views are `private`.
- `PUT` is a partial update: `name`, `view_type`, `config`, `sharing`,
  `shared_with`; omitted fields keep their stored value and only the owner can
  update or delete the view.
- The localStorage fallback uses `kanbanos_board_views:<boardId>`; the default
  view uses `kanbanos_board_default_view:<boardId>:<identityId>`.
- Filter groups are AND-ed; values within a group are OR-ed.
