# Changelog

All notable changes to KanbanOS are documented here. Format based on
Keep a Changelog; versioning is semantic. Dates are delivery dates.

## [Unreleased]

### Upgrade notes

- Tags that rules or `POST /tags/bind` set on cards appear on those cards now.
  Migration `000068` moves them; nobody saw them before. It publishes no events
  and runs no rules. The version of a card that gets a tag goes up by one, so
  that a page opened before the upgrade cannot save the card without the tag
  (card #491).
- **Rules for "a card is edited" (`entity_updated`) now also run when a rule or
  `POST /tags/bind` changes a card's tags**, because that is an edit like any
  other: it publishes `task.updated`, which also reaches webhooks and agents. A
  rule does not start itself again this way (card #491).
- `POST /tags/unbind` on a card removes any tag of the card, also one that a
  person set. Nobody needs more rights for binding and unbinding than before
  (card #491).
- While migration `000068` moves tags, changes to those cards wait. While it
  changes comments, comments cannot be written, and at the end not read either.
  (Card #491; how long this takes is still to be measured.)

### Added

- The action `send_notification` can go to the card's reporter, with
  `"identity_id": "reporter"`. Like everybody else, a reporter is not told about
  a card that they may not see (card #491).
- Three more ready-made rules: tell the reporter when a card is done, tag cards
  that enter a state, and comment when a card enters a state (card #491).
- The tags of an open card can be removed one by one (card #491).

### Changed

- A comment by a rule shows the name of the rule instead of "system", and does
  not begin with `[automation:…]` any more. Comments that exist already are
  shown the same way; if the rule is gone, their origin is "Automation". The API
  names the rule in the new field `automation` (card #491).

### Fixed

- A tag set by a rule was stored where no board, filter, search or rule looked.
  Cards have one place for tags now (card #491).

## [1.5.0] - 2026-12-28

### Upgrade notes

- The worker does not start any more when the database lacks a table or column
  that it needs, and its log names what is missing. Run the migrations before you
  start it; events wait meanwhile. The server starts, but `GET /health` answers
  `degraded` (still with HTTP 200) and administrators see a notice (card #489).
- Migration `000065` fills two tables for the analytics report from all past
  events. Changes to cards wait meanwhile, and reads continue: one to two minutes
  for 1,000,000 events on a busy machine (card #486).
- Migration `000066` works out the flow figures of all cards that were ever
  cancelled, restored, reopened or reverted again. Changes to cards wait
  meanwhile (card #490).
- **`make migrate-down` and `kanbanos-migrate … down` now revert a migration.**
  Until now they applied pending ones. If a script calls them, check that it
  means it. They have no default database any more: name it with `DATABASE_URL`
  or `-database` (card #490).

### Added

- When a rule, a notification, a webhook or an agent subscription cannot be
  handled for an event, the worker tries that part again, 8 times within about 18
  hours. Before, it was logged and lost. After that, tenant administrators see a
  notice at the top of the web app and can try it again under "What did not run"
  in the settings, or with `/failed-steps`. New metrics:
  `kanbanos_event_step_failures_total` and `kanbanos_event_steps_given_up`. A
  part that is done late can come after later events (card #489).
- "New rule" on the Automations page offers ready-made rules, for example "Tell
  somebody when a card is overdue". Each says in a sentence what it will do and
  asks only for what is missing; "Start from scratch" opens the empty form
  (card #487).
- An automation rule can be copied, also for another board. The copy is switched
  off, and what the other board does not have, such as a state, has to be chosen
  again (card #487).

### Changed

- **Figures in the cumulative flow change, also for past days.** The flow did not
  notice when a card was cancelled, restored, reopened or put back to an earlier
  state, so cards that nobody worked on stayed in progress. Now a cancelled card
  counts in the cancelled state of its workflow, or leaves the flow if there is
  none, and the others count in the state they went to. Lead and cycle times of
  all other cards stay the same (card #490).
- The analytics report of a large tenant takes about one second instead of 8 to
  15: with 200,000 cards and 1,000,000 events its figures are kept up to date
  as cards change, instead of being worked out from every event on each request.
  The numbers are the same (card #486).
- The web app runs on React 19. The start page downloads 22 KiB more (gzip, 24 %),
  because React itself grew by that much (card #485).
- The web app is checked with TypeScript 6. `web/tsconfig.json` has
  no `baseUrl` any more and names the Node types; the `@/` paths work as before
  (card #485).

### Fixed

- `kanbanos-migrate` ignored a direction given as an argument and always applied
  migrations. It now follows `up`, `down` and `status`, refuses anything else
  before it touches the database, and prints how many migrations are applied. If
  the last applied migration has no file in this release, `down` stops instead of
  reverting an older one (card #490).

## [1.4.0] - 2026-12-28

### Upgrade notes

- **If nobody gets notifications, this release repairs it.** A database that was
  migrated on 2026-12-22 can lack the tables `notification_preferences` and
  `notification_mutes`, because two migrations had the number 7 that day. Every
  notification then failed with an error in the worker's log. Migration `000064`
  creates the tables where they are missing. Notifications that failed before
  are not sent afterwards (card #488).
- Migration `000057` builds three indexes for the board's activity feed and
  blocks writes to comments and to the transition history meanwhile. Reads
  continue (card #398).
- Rules with the trigger `task_assigned` and webhooks and agent subscriptions for
  `task.assigned` now also get cards that are created with assignees. If you have
  a rule for `entity_created` that made up for this, remove it, or people are told
  twice (card #483).
- `assignee_ids` in `task.assigned` now holds only the assignees that a change
  added. A webhook or rule that needs all of them has to read the card (card #483).

### Added

- Priority and due date can be changed in the card panel (card #484).

### Changed

- Large boards and workspaces read much less from the database: the task list
  filtered by `blocked` or `min_votes` or sorted by votes, the board's activity
  feed, and the snapshot of a board with more cards than its limit. Numbers are
  in `docs/development/api-performance.md` (card #398).
- A truncated board snapshot lists in `dependencies` and `links` only
  relationships between the cards it returns. Before, it also had those of cards
  that were left out (card #398).
- Notifications and their emails name the card: "#12 Fix login was assigned to
  you" instead of "Task assigned to you". The text names the card as it was
  called then; notifications from before the upgrade keep their old text.
  Cancelling and reopening quote the reason. People who only watch a card, and
  messages from automations, are no longer told that it was assigned to them
  (card #484).
- **Assign to…** for selected cards searches all members, as the card's own
  picker does. Before, it offered only people who already had a card on the
  board. The result says when a role does not let the person see a card
  (card #484).
- Closing a card as a duplicate finds the original by number or title, not by
  id (card #484).
- On phones the filter panel takes at most a third of the screen and scrolls, so
  the first card stays visible (card #484).

### Fixed

- The board's task list showed an estimated total when it was filtered only by
  `blocked`, `voted_by`, `min_votes`, `resolution`, `duplicate_of` or a triage
  state. These totals are exact now (card #398).
- **Whoever is assigned to a new card is told.** Creating a card with assignees
  now publishes `task.assigned` as well: each of them is notified, except the
  author, rules with the trigger `task_assigned` run, and agents that subscribed
  to it hear of it. This happens at creation, also while the card waits in
  triage. Later changes tell only the assignees they add; before, an edit told
  everybody on the card again (card #483).
- After a comment is posted by keyboard, the focus is back in the comment field
  (card #484).
- The card panel, its edit conflicts and the triage inbox show names and card
  numbers where they showed parts of ids. So do the headings of the notification
  list and the muted cards in its settings (card #484).
- **Re-apply my edit** after an edit conflict sends only the change that failed.
  Before, it also sent an unsaved draft of the other text field. Saving the title
  no longer discards an unsaved description, or the other way round (card #484).

## [1.3.0] - 2026-12-28

### Upgrade notes

- **Update the server and the worker together.** The server only queues automation
  alerts now, and only the new worker sends them (card #476).
- **Agents: a release or a result can now be refused.** Releasing a card that the
  agent does not hold, and reporting on an execution that has ended, answer `409
  conflict`. Stop the work and read the card again (cards #475 and #481).
- Migration `000059_agent_work_counters` corrects the agents' active-task
  counters once. It also cancels open executions of cards that the agent no
  longer holds, and all but the newest open execution of an agent for one card.
  A result sent for one of those afterwards is refused (card #475).
- Migration `000063_cancel_unassigned_executions` cancels open executions of
  cards that are cancelled or archived. It adds a trigger to `tasks`, which
  blocks writes to cards for a moment (card #481).
- Migration `000060` adds a table for automation alerts and a small index on
  `webhook_deliveries`, which blocks writes to that table while it is built. Run
  it before starting the new server and worker. Alerts are now sent by the
  worker only; the server just queues them (card #476).
- **The worker now deletes old finished deliveries.** From its first minute on it
  removes email, webhook and automation alert deliveries that were delivered,
  given up or cancelled more than 90 days ago, at most 10,000 per table and
  minute. They also disappear from the delivery lists and, for alerts that were
  given up, from the run history. To keep everything, set `DELIVERY_RETENTION=0`
  before you start the new worker. Migration
  `000062` adds an index on the alert table (card #480).

### Added

- `npm run smoke` in `web/` does ten everyday tasks in a real browser against a
  throwaway database, for a check before a release (card #413).
- Ctrl K (Cmd K) finds every card of the workspace, not only recently opened
  ones: by number (`12` or `#12`), title, type, priority, state, tag or assignee.
  Cards that wait in triage say so. The new parameter `GET /tasks?find=` answers
  it with one page and no total, so it stays fast on large boards (card #413).
- After you create a card, a message offers **Open**, and **Put on board** when
  the card waits in triage (card #413).
- The "..." menu of a board card has **Open**, **Move** and **Assign**, also on
  phones, where cards cannot be dragged. Closing a dialog opened from it returns
  the focus to the menu button (card #413).
- `DELIVERY_RETENTION` sets how long finished email, webhook and automation alert
  deliveries are kept (card #480).
- In the triage inbox, **Accept** on a card decides at once, without a dialog.
  Accepting a selection still offers a note. The focus moves on to the next card
  (card #413).
- **Duplicate** in the triage inbox finds the original card by number or title;
  before, it asked for the card's id (card #413).
- Releasing a card publishes `task.released` and `task.updated`, so boards,
  webhooks, agent subscriptions and `entity_updated` rules notice it (card #475).
- A tenant can limit which cards, boards and nodes people and agents read to what
  their roles cover. The setting is off by default. **Settings › Who can read
  cards** and `GET /tenants/{id}/reading` show beforehand who would lose sight of
  how much; the switch there and `PUT /tenants/{id}/reading` turn it on and off.
  Both need a tenant-wide `configure` role. A card says which of its assignees
  cannot see it (`assignees_without_access`). Something hidden answers like something that does not exist,
  in lists, search, notifications, email, agent events and live updates. Webhooks
  and entities are not limited. Includes migrations 000056 and 000061. See
  [limiting who reads cards](docs/operations/limited-reading.md) (card #383).
- `task.updated` events carry `old_board_id` when the card changed its board
  (card #383).

### Changed

- The card panel shows the moves above its tabs, so they are visible without
  scrolling and from every tab. The tab "Thread" is now called "Comments"
  (card #413).

### Fixed

- The triage inbox shows card titles on phones; they were cut to their first few
  letters (card #413).
- The app no longer hangs when it is open in about six browser tabs. Each tab held
  `GET /inbox/stream` open, and the agent event page also `GET
  /agent/events/stream`; without HTTP/2 a browser allows six connections per host.
  Notifications now arrive over the tab's WebSocket, are refreshed once after a
  reconnect, and every 30 seconds while the socket is down. The agent event page
  asks every 3 seconds. Both streams stay for other API clients (card #482).
- An agent's active-task counter and executions stay right when cards are
  claimed and released, also with parallel requests. Claiming a card twice
  returns the running execution and changes nothing. A release cancels the open
  execution, so it no longer counts towards the limits. Releasing a card that the
  agent does not hold, and a result for a finished execution, are now refused
  with `conflict`; both used to lower the counter (card #475).
- Taking an agent off a card, in any way, and cancelling or archiving the card
  now cancel the agent's open execution for it. Before, it occupied a place
  until the agent reported, and for good if the agent never did. A later result
  is refused with the reason (card #481).
- **An automation alert that cannot be sent is tried again**, up to 8 times with
  growing pauses, for each recipient and channel separately. Before, it was lost,
  and one recipient that failed kept the alert from the others. Alerts that were
  given up are shown in the rule's run history with channel and reason, including
  those that the email or webhook queue gave up (card #476).
- **Quiet hours hold automation alerts back instead of dropping them.** Alerts,
  escalations and digests are sent once when quiet hours end, also when the rule
  has recovered meanwhile (card #476).

### Security

- The web build tools are updated together: Vite 8, Vitest 5, the React plugin 6
  and ESLint 10. This closes the open alerts for Vite, Vitest, Tinypool,
  launch-editor and esbuild. They affected development and tests, not the built
  app, which looks and works as before and supports the same browsers. Building
  the web app now needs Node 22.22.2 or later; CI also runs ESLint (card #477).

## [1.2.0] - 2026-12-25

### Upgrade notes

- **Automation rules now assign cards with the rights of whoever last saved
  them.** An `assign_user` action fails, and its run says why, if that person is
  no longer active or lacks the `assign` permission on the card. Somebody with
  the permission has to save the rule again. Rules last saved before the upgrade
  count as saved by their creator (card #403).
- Run the migrations before starting the new server. Migration `000053` blocks
  writes to cards for a moment while it builds an index: about 0.7 s per 50,000
  cards, or 4 s on a busy machine. Reads continue (card #365).

### Added

- Automation rules can use the trigger `wip_limit_exceeded`, for all boards, one
  board or one column. A rule runs once when a card puts a column over its limit
  and again only after the column was back within it. The dry run shows how full
  the watched columns are. A rule whose board is archived, deleted or has no
  limit shows that in its `problems` and as one failed run. Migration
  `000052_automation_wip_over` adds a table; moving a card does no extra work
  (card #403).
- The automation action `assign_user` also assigns agents that have the
  capabilities the card type requires, and the card's reporter with
  `"identity_id":"reporter"`. The rule form has pickers for it. An assignee who
  was deleted or is no longer active shows at the action (card #403).
- Recurring cards: automation rules can use the trigger `scheduled` (daily,
  weekly, monthly or a cron expression, in a time zone) and the action
  `create_task`. Each due time creates one card, also with several workers,
  after a restart and over daylight saving changes; after downtime only the
  latest missed time is made up. Saving such a rule needs `create` on its board.
  The rule form shows the next runs, and `POST /automations/schedule-preview`
  computes them. Runs now record the rule's key and who last saved it (migration
  `000055_scheduled_automations`; card #384).

### Changed

- Analytics: the report takes less than half the time on a tenant with a long
  history. It reads only what it replays from each event, not the whole payload
  and the card's title (card #398).
- Development: the API performance harness covers list filters and sorts, card
  details, create, inbox, activity, analytics and the worker, can seed a board
  with 50,000 cards, and checks a budget of database pages per request with
  `make perf-budget` (card #398).

### Fixed

- The task list applies its component, affected version, fix version and
  milestone filters; `GET /tasks` ignored them. An id that is not a UUID returns
  `400`. `GET /tasks` names query parameters that it does not know in
  `meta.unknown_parameters` instead of ignoring them silently (card #365).
- The text search of large boards uses an index (migration 000053). The browser
  and the server now match the same cards: a search may span the state and a tag,
  and an assignee is found by name only, not by a tag and a name together
  (card #365).
- Operations with several writes are now all or nothing: creating, importing,
  redrafting and publishing a configuration, registering a person or an agent,
  creating a tenant, claiming and releasing a card, execution progress and
  results, handoffs, agent presence, reviews, rolling a cycle forward and
  changing notification preferences. Their events are stored in the same
  transaction. A configuration version whose publication fails stays a draft. A
  configuration key that an earlier failure left without a version can be
  created again. `scripts/incomplete-writes.sql` lists older leftovers
  (card #399).
- Publishing a `task_type` configuration creates or updates the task type. It
  always failed because the new record had no id (card #399).
- Automation alert digests: a digest that cannot be sent, for example because
  the database is busy or the worker stops, is sent by a later run instead of
  being lost, and does not hold up the digests of other automations. The worker
  logs the failure with the automation's id (card #371).
- The workflow, board, entity and agent administration pages show the server's
  reason when it refuses a change; before, they showed only `Request failed
  (409)`. Errors about one field name it in `details.field`, and the forms mark
  and focus that field (card #385).
- Moving a hierarchy node publishes `hierarchy.node.moved` with the old and new
  parent, and the hierarchy page and open boards refresh on it. The event list
  in the documentation names only events that are published: `task.started`,
  `board.created`, `board.updated`, `hierarchy.node.created`,
  `hierarchy.node.updated`, `entity.created`, `entity.updated`,
  `entity.archived`, `configuration.published` and `automation.executed` never
  were, and are gone from it (card #385).
- Access is granted and reviewed by name on the Agents and Settings pages: pick
  a workspace, node or board by searching or by pasting an id, read in words
  what the person will be able to do and where, and see names and links instead
  of ids. Revoking a person's last access or your own administration warns
  first, and nothing is requested that the server would refuse. Automation
  recipients, assignees and boards are picked by name too. `GET /memberships`
  returns `resource` (name, path, archived), `GET /hierarchy/search` returns
  `path_names`, and `GET /boards` accepts `q` (card #411).
- Everyday tasks (card #413):
  - An open card can be assigned: "Assign to me" and "Change assignees" in the
    card panel. Before, a card already on its board could only be given to
    people who had another card on that board. Assigning a card that waits in
    triage puts it on its board.
  - New Task has a field for each attribute its card type requires. Before, a
    bug or an agent execution could only be created by writing JSON by hand.
  - A card opened just after it was moved, or changed by a bulk action, undo or
    redo on the board, shows its new state instead of the old one.
  - An assignee is no longer shown a second time on the board card, as an agent.
  - The shortcut sheet lists the right keys for a board card: `o` opens it,
    `Enter` edits its title.
  - The keyboard stays in the search field after a link to a card is added.

## [1.1.0] - 2026-12-25

Everything merged since the 1.0.0 snapshot.

### Upgrade notes

- **Scoped roles now stay in their scope; some people may lose access.** A role
  held on a workspace, node or board used to count on other nodes and boards
  the same identity could reach. Before upgrading, run the read-only access
  report from the new release against your current database and re-grant what
  is still needed on the right scope:
  `kanbanos-access-report -database "$DATABASE_URL"` (in the image:
  `/app/kanbanos-access-report`). It lists, per identity, the resources and
  actions that end. No role or membership data changes, and no access is added.
  See [authorization](docs/api/authorization.md#checking-access-before-an-upgrade).

- **Moving a card, and giving a board an owner node, now need permission at the
  destination.** Tenant-wide roles, including all seeded accounts, keep what they
  have inside a workspace. The access report does not list these changes. Who
  loses what:
  - Holders of `create` or `edit` on only a workspace, node or board can no longer
    move a card to a board, or put it under a parent card, where they lack
    `create`, or create one there by also naming a place of their own.
  - A role with `edit` but not `create` (no seeded role is like that) can no longer
    move cards at all.
  - Holders of `configure` on only a node or board can no longer make an unrelated
    node the owner of a board, by creating or importing it.
  - Nobody, whatever the role, can put a card on a board of another workspace, own
    a board with a node of another workspace, or move or create a node under a
    parent in another workspace. Existing data that does so is left as it is.

- **Run the migrations before starting the new server and worker**, and stop old
  workers first. Migration `000045` blocks card writes for about 3 s per 50,000
  cards while it builds an index.

- **Requests now have time limits.** Ordinary requests end after 2 minutes and
  attachments after 15; event streams have no limit. A server without a free
  database connection answers `503` with `Retry-After`. The variables are in
  `.env.example` (`HTTP_*_TIMEOUT`, `HTTP_TRANSFER_TIMEOUT`,
  `DB_ACQUIRE_TIMEOUT`).

- **API clients that update boards:** `PUT /boards/{id}` keeps a field that is
  left out; send it empty to clear it. `workflow_key`, `default_view` and
  `allowed_views` used to be ignored and now take effect.

- **MCP clients must send only the arguments a tool knows.** Unknown ones were
  ignored and now fail with `validation_failed`.

- **Ids of another tenant or of nothing are refused** in requests that store
  them. `scripts/foreign-references.sql` and `scripts/misplaced-nodes.sql` list
  existing rows of that kind; they change nothing.

- **Automation rules for stale cards without `state_keys` start to act**, on at
  most 100 cards per rule and scan. Review them, or preview them with the dry
  run on the automations page.

### Fixed

- Saving in the board designer no longer clears the board's icon, color and card
  fields, the swimlane field, the other WIP options, or a column's description
  and collapsed state. Workflow and Default view are now saved; before, the page
  said "Board saved." and dropped them. A board with cards keeps its workflow.
  `PUT /boards/{id}` now keeps a field that is left out and clears one that is
  sent empty; a client that cleared fields by leaving them out must send them
  empty ([details](docs/api/rest-api.md#boards-and-views)). The entity designer
  no longer drops the settings that it does not show, such as formulas,
  sensitivity and lifecycle statuses, and renaming a transition in the workflow
  designer no longer changes its key (card #397).
- Creating or importing a configuration, and changing a published one, work
  again. Each failed with `400` because the new version was stored without its
  tenant (card #344).
- A new hierarchy node takes the workspace of its parent when the request names
  none, instead of being refused, and the error for another workspace says what
  is expected. `scripts/misplaced-nodes.sql` lists nodes from earlier versions
  that are in another workspace than their parent; it only reads (card #372).
- Saving tenant settings or a board definition no longer silently replaces what
  someone else saved meanwhile. `PUT /tenants/{id}` and `PUT /boards/{id}` accept
  an optional `expected_version` and answer 409 with the current version when it
  is out of date; clients that send none keep working. The settings page and the
  board designer keep your input, show what changed, and let you load it or save
  again. Tenants, workspaces and boards now return a `version` (migration
  000046). [Concurrent updates](docs/api/concurrent-updates.md) lists how every
  update in REST and MCP behaves (card #356).
- Worker: stopping it in the middle of a batch no longer repeats events. What an
  event causes (automation actions, notifications, queued webhooks and email,
  agent event deliveries) now commits together with the mark that it is
  published, one event at a time; before, up to 50 events could be handled
  again, with new webhook delivery ids. Sending webhooks and email stays
  at-least-once, with an unchanged delivery id. An event that keeps
  losing its database connection is set aside for a while instead of blocking
  the others. Stop old workers before starting new ones (card #272).
- Clicking a card or a link in the dependency graph works with a mouse and a
  pen: the canvas took the pointer on press, so the click never reached the
  card. It now takes it once the pointer has moved, so a drag that starts on a
  card still pans and does not open it. A drag no longer selects text, which
  could stop the next drag, a one-finger drag pans instead of scrolling the
  page, and links are easier to hit (card #382).
- The dependency graph is a named group with the number of cards and links, no
  longer an image, so assistive technology may not skip the cards and links in
  it. A link that gets keyboard focus has a visible mark and moves into view
  (card #368).
- Cards open from the triage inbox and from the cycle panel: the title is a link
  to the card drawer, as in the task list. When the drawer closes, both lists
  are read again and focus returns to the title, or to the next card if the card
  left the list. In the dependency graph the focused card has a visible ring and
  moves into view, the arrow keys pan, `+`, `-` and `0` zoom and reset, and
  focus returns to the card when its drawer closes (card #347).
- Task list rows open from the keyboard: the card title is a link with a visible
  focus ring that also opens in a new tab, and focus returns to the row when the
  drawer closes. Version rows in the hierarchy and workflow designers open from
  the keyboard too (card #289).
- Board filters and search find cards beyond the 1,000 that a large board
  loads. The board snapshot takes the board's filters as query parameters and
  answers with the matching cards and counts of the whole board; boards that
  are fully loaded are still filtered in the browser without a request. The
  milestone, component and fix version filters, which had no effect or matched
  nothing on any board, work (card #338).
- Bad requests that answered `500` with database text now get a clear error. A
  duplicate name or key is `409` for components, versions, milestones and card
  templates. A missing `workspace_id` on the component, version and milestone
  lists, a workspace the tenant does not have, and an id that is not a UUID are
  `400`. Saved views accept only the supported view types and an object as
  config. Removing a card from a milestone it is not in returns `404` and keeps
  its milestone (card #325).
- Every exported board can be imported again, including boards with a dash in
  the key (the demo boards and every renamed import) and boards with filters
  saved in the web app. An import is one transaction, so a failure leaves
  nothing behind. An import that replaces a board now also stores its type,
  workflow, owner node and views; a board with cards keeps its workflow, and an
  import with another one is refused with `409` (card #325).
- Administration pages (automations, workflow, hierarchy, entity types, agents,
  feature flags, settings) offer an action only to people the server allows it.
  Others can read as before and see which permission is needed. When roles
  cannot be loaded, the actions stay and the server decides. Deleting an
  automation rule that someone changed in the meantime warns first;
  `DELETE /automations/{id}` accepts `expected_version` (card #375).
- Automations page: enabling, disabling or saving the routing of a rule no
  longer drops its condition groups, `debounce` and `stop_on_action_error`, and
  the routing card can no longer save one rule's definition over another.
  Updating a rule checks its conditions as creating one does (card #339).
- "Create board" is offered only to people the server lets create one in that
  workspace: a role held in another workspace no longer counts. The archive note
  in the board's bulk bar follows the same rule. `workspace_id` of a node or
  board membership in the API is now the workspace that node or board is in
  (card #291).
- Automations page: enabling, disabling or saving the routing of a rule no
  longer drops its condition groups, `debounce` and `stop_on_action_error`, and
  the routing card can no longer save one rule's definition over another.
  Updating a rule checks its conditions as creating one does (card #339).
- Hierarchy: moving a node takes its whole subtree along and orders it after its
  new siblings, or at the given `position`; before, every move failed with an
  internal error. Two moves at the same time cannot form a loop, and nothing
  moves below an archived node. Roles on the old and new parent apply at once.
  The hierarchy page keeps its open branches after a change and its tree when a
  reload fails, and it and the hierarchy designer show the server's reason when a
  change is refused. `GET /hierarchy-nodes/{id}/descendants` no longer includes the
  node itself, and the node search takes `%` and `_` literally (card #341).
- Retrying and replaying the run of a `task_stale` rule works; it always
  answered with a conflict. Replaying a replay no longer posts its comment
  twice, `remove_tag` succeeds when the card no longer has the tag, a caller that
  disconnects no longer leaves a run in `running`, and a retry is refused when
  the rule has another type of action at that position. A run ends after 10
  minutes, and a retry or replay left behind by a killed server blocks others
  for at most an hour. Includes migration 000050 (card #332).
- Attachments: uploading a file that stays locked for more than 5 seconds
  returns `409` instead of `500`, and garbage collection ends its run after 3
  storage timeouts in a row (card #332).
- The task list search and the dependency picker wait for a short pause in
  typing (or Enter) instead of sending a request per keystroke, and keep the
  previous results on screen, marked as updating, until the new ones arrive
  (card #270).
- Overdue notifications and the `due_date_approaching` and `due_date_exceeded`
  automation triggers now work; the settings offered them, but nothing fired
  them. Assignees of an open card are told once per due date that it is
  overdue, and a rule runs once per card and due date. Only due dates that
  passed within the last 24 hours count, so an upgrade does not announce or act
  on old cards. Existing enabled rules with these triggers start to run: review
  them before upgrading. Includes migration 000049 (card #293).
- Automations: muting and unmuting alerts applies only to the automations of
  the caller's tenant; any other id, also one that does not exist, returns
  `404`. Migration 51 moves alert states that were stored under another tenant
  back to the tenant of their automation, keeps their failure counters and
  clears their snooze.
- **Stale rules without `state_keys` now fire.** A `task_stale` automation whose
  trigger config leaves `state_keys` out matched no card at all; it now matches
  cards in every open state, in the scan and in the dry run. Existing enabled
  rules of this kind start to act on the next scan after the upgrade: review or
  disable them first. An empty list means the same and no longer includes cards
  in a terminal state; name such a state to match it. One rule acts on at most
  100 cards per scan (one scan a minute), oldest first, and reaches the rest in
  the next scans. `max_runs_per_hour` now applies to these rules too, and dry
  runs no longer count towards it for any rule.
- Stale rules: one rule or card that fails no longer stops the scan for the rules
  after it; the worker logs its ID. A threshold or board ID that is not valid is
  refused when the rule is saved; a rule that already has one shows the problem
  and can only be saved as disabled. `POST /automations/{id}/dry-run` lists and
  records at most 100 cards, those not handled yet first; the new fields `total`,
  `pending` and `truncated` say how many match, how many of them are not handled
  yet and whether the list is cut off. The automations page has a button for it.
- The scan of stale rules asks the database only for cards that a rule has not
  handled yet, with one query per rule instead of one per card. Conditions that
  skip old cards do not hold back the ones behind them (card #355).
- Hierarchy: moving a node (`POST /hierarchy-nodes/{id}/move`) works again; it
  failed with `500` while rewriting the paths below the node.
- Repositories: upserts of agent profiles, agent presence, reviews, tag
  bindings, workflow definitions and card classifications, and socket push
  leases check the tenant in the SQL statement. A card for a workspace that the tenant does not have
  returns `400`. An integration test runs every repository method that takes a
  tenant with the ids of another one.
- Attachments: an attachment is always created from the bytes in the request.
  The metadata-only JSON form of `POST /tasks/{id}/attachments` (`storage_key`
  without `data_base64`), which no KanbanOS client used, now returns `400`.
  Downloads send only PNG, JPEG, WebP and GIF inline; any other recorded type
  is an `application/octet-stream` download. A delete or a failed upload no
  longer removes stored bytes that another attachment uses, also when the two
  happen at the same time.
- Attachments: the worker's garbage collection checks each file again and
  removes it under the same per-file lock, so a file uploaded again during a
  run is kept. Uploads write their bytes before the database transaction, so
  slow storage no longer holds database connections that other requests need.
- Server: clients that stall while sending a request, stop reading the answer or
  leave a connection idle are disconnected (`HTTP_*_TIMEOUT`). Streams, long
  polls, WebSockets, MCP and attachment transfers are exempt.
- Server and worker: waiting for a database connection is limited
  (`DB_ACQUIRE_TIMEOUT`, 5s and 1m). The API then answers `503` `unavailable`
  with `Retry-After` instead of hanging, and the worker tries events and
  deliveries again later: an event still takes effect once, and the wait does
  not count as a failed attempt. `DB_MAX_CONNS` sets the pool size, and
  `kanbanos_db_pool_acquire_timeouts_total` counts the waits that ended.
- Worker: webhook and email delivery run beside the event loop, so an endpoint
  that hangs no longer delays events, notifications, automations and due scans.
  Batches are sent concurrently (8 webhooks, 4 emails at a time) and end before
  their lease; on shutdown, deliveries in progress get 5 seconds to finish.
  Webhooks can therefore reach one endpoint in any order: see `occurred_at`.
- Webhooks: a delivery is recorded whatever the receiver answers. A response
  that was not valid UTF-8, contained a NUL byte or was cut inside a character
  at 4096 bytes could not be stored, so the delivery stayed `delivering` with
  0 attempts and was sent again after every 2-minute lease. One delivery that
  cannot be recorded no longer stops the rest of its batch (webhooks and email).
- Closing a card now stores its resolution, resolved date and duplicate link;
  before, only the response showed them. Cancelling a card records the
  resolution `cancelled`, and reopening, restoring or reverting it to an open
  state clears the resolution (card #269).
- Notifications: mentions in comments longer than 140 bytes are no longer lost
  when the preview was cut inside a non-ASCII character.
- The card timeline (`GET /tasks/{id}/timeline` and the drawer's Timeline tab)
  failed on every request against PostgreSQL because it compared a text column
  with a uuid parameter. It now loads, and an integration test covers every
  timeline source, filter and page.
- Closing or reopening a milestone in the web app no longer erases its version,
  description and due date, and a failed close, reopen or delete now shows an
  error (card #220).
- Task drawer: "Revert to …" opens its dialog at once on the Activity tab, a
  transition opens one dialog instead of two stacked ones, and a closing
  transition with required fields collects the fields and the resolution
  together. Task list cells line up with their headers again (card #221).
- Boards with more than 200 cards no longer lose the older ones: the snapshot
  returns up to 1,000 cards (`limit` up to 2,000) instead of being cut to the
  public page size. Beyond that it reports `truncated`, and `total`, the new
  per-column `card_count` and WIP usage cover every card. The web board says
  when older cards are not shown.
- Retrying or replaying an automation run now performs `change_status` and
  `create_comment`; both were skipped and reported as completed. The worker and
  the API share one executor, and a retry or replay acts with the caller's own
  permissions on the card. Actions that are unsupported (`update_entity`,
  `assign_user`, `assign_agent`, `create_task`, `trigger_webhook`,
  `start_agent_execution`, `request_approval`, `move_entity`) or lack required
  config now fail the run with the reason instead of doing nothing (card #280).
- Automations no longer offer types that never worked. Saving a rule with an
  unsupported trigger (`wip_limit_exceeded`, `scheduled`, `webhook_received`) or
  action, or without an action's required config, is refused with the reason.
  Existing rules like that stay readable, say why they cannot run (`problems`)
  and can be disabled or deleted. The web form takes its types from the new
  `GET /automations/catalog` (card #294).
- `POST /hierarchy-nodes` looked up the node type without a tenant and always
  failed, and `add_tag` automations always failed because the worker has no
  identity; both work (KOS-IMP-31).
- WebSocket live updates work (KOS-IMP-34). Every upgrade of `/api/v1/ws`
  failed with a 500 because the logging, metrics and tracing wrappers hid the
  connection, and nothing fed the hub. The server now tails `domain_events`
  and `notifications`, woken by `LISTEN/NOTIFY`, so boards and the
  notification bell update without a reload. Event messages carry ids and
  types but no `payload`. Replay after a reconnect works, a slow client is
  dropped instead of delaying the others, presence is per tenant, and a
  connection ends within a minute of its credential being revoked or its
  token expiring. `GET /agent/events/stream` is flushed per event, and the
  MCP `GET /mcp` stream no longer fails, when metrics are enabled.
- `GET /boards/{id}/activity` no longer fails with a 500 on every request
  (KOS-IMP-35). Each source of the feed is now limited to the requested page
  and read through the board's tasks, and the caller needs `view` on that
  board; migration
  `000012_domain_events_aggregate_idx` adds the index this needs.
- `POST /boards` (and board update/archive) now authorize through the policy
  service instead of being open to any authenticated identity; reads require
  `view`, writes require `configure`/`archive`. Duplicate board keys and view
  configuration are validated with actionable errors.
- Task updates enforce `expected_version` (KOS-IMP-33): `PUT /tasks/{id}` and
  `parent_child` relationships now increment the task version, so a second
  write with the same version returns 409 `concurrency_conflict` instead of
  silently overwriting. Clients must use the `version` from each response.
  Task updates, claims, comments, comment resolution and `parent_child`
  relationships commit with their events in one transaction. `parent_id: ""`
  clears the parent; other values must name an existing task in the tenant and
  may not create a cycle. `DELETE /task-relationships/{id}` requires `edit` on
  the source task. The calendar, task drawer and agent console send the latest
  version and explain a conflict.
- The web client reads the server's error envelope (`{"data": {"error": ...}}`),
  so error messages and codes such as `concurrency_conflict` reach the UI
  instead of a generic "Request failed (409)" (KOS-IMP-33).
- The shared `Select` no longer clips its label text: a fixed `h-9` combined
  with the forms plugin's vertical padding left an 18px content box for a
  20px line. It also respects caller widths such as `w-56` instead of always
  stretching to `w-full` (`web/docs/board-ux.md`).

### Security

- Workspace, board and node ids in requests must belong to the caller's tenant
  for views, tags, entity and task types, entities, hierarchy nodes,
  automations, configurations, memberships and agent subscriptions. Unknown and
  foreign ids get the same answer. Existing rows are not changed;
  `scripts/foreign-references.sql` lists them (card #344).
- Card moves are authorized at both ends: `edit` where the card is, `create` on
  the new board or parent. A card created on a node and a board needs `create` on
  both, and a board's owner node needs `configure`. Board imports leave out an
  owner node that is not in the target workspace (card #319).
- Authorization counts only roles from memberships that cover the resource:
  tenant-wide, its workspace, its node or a node above it, its board, or the
  node that owns its board. A task or board named only by id is located first.
  A failed scope or capability lookup denies the request.
- Transition rules of type `role` count exactly the roles that permissions
  count, including one held on the node that owns the card's board or above it
  and, for a card on no node or board, one held inside its workspace. Such a role
  satisfies an `allow` rule and triggers a `deny` rule.
- Creating a card or entity on a node of another workspace is a validation error.
- Attachments: an attachment is always created from the bytes in the request.
  The metadata-only JSON form of `POST /tasks/{id}/attachments` (`storage_key`
  without `data_base64`), which no KanbanOS client used, now returns `400`.
  Downloads send only PNG, JPEG, WebP and GIF inline; any other recorded type
  is an `application/octet-stream` download. A delete or a failed upload no
  longer removes stored bytes that another attachment uses, also when the two
  happen at the same time.
- `required_permissions` on a workflow transition is now enforced. It was
  documented and stored, but never checked. Workflows that declare it deny
  callers who lack one of the permissions; workflows that do not are
  unaffected.
- Archiving a card (`DELETE /tasks/{id}`) now requires the `archive` permission
  on the card, like cancelling. The seeded `member`, `viewer` and agent roles do
  not have it and get `403`; `tenant_admin` and `workspace_admin` do. Grant
  `archive` to a role to let it archive. Each archive now writes a
  `task.archived` event in the same transaction, so automations with the
  `entity_archived` trigger also run for archived cards. The board's bulk bar
  tells people whose roles do not include archiving.
- Automation loop protection now works: events caused by an automation carry
  the rule and chain depth, so rules that trigger each other stop after 5 runs
  and a rule no longer reacts to its own action. The stop appears as a failed
  run that names the rules. Clients cannot set these markers.
- Configuration, automation, task type, entity, hierarchy, tag and agent
  profile writes are authorized (KOS-IMP-31). Before, any authenticated
  identity, including a `viewer`, could rewrite workflows, automations and the
  hierarchy. Configuration, automations, types and the tag vocabulary need
  `configure` on the tenant; entity and node writes need the matching
  permission on the node, so node-scoped memberships work; tagging needs `edit`
  on the target. An agent may only change its own status and endpoint. See
  `docs/api/authorization.md`.
- Webhook administration is authorized and deliveries can no longer reach
  internal services (KOS-IMP-32). Before, any authenticated identity could
  register a receiver for every tenant event, and could make the worker request
  internal addresses and read the answer. All `/webhooks` routes and other
  owners' notification rules now need `configure`. The worker checks the
  address it connects to and refuses everything that is not public, does not
  follow redirects and ignores proxy variables. **Upgrade note:** receivers on
  an internal network stop getting deliveries until their range is listed in
  the new worker setting `WEBHOOK_ALLOWED_CIDRS`.
- Identity, credential, membership, tenant and workspace administration is now
  authorized (KOS-IMP-30). Before, any authenticated identity, including a
  `viewer`, could grant itself `tenant_admin`. Identity, credential and
  membership writes, and reading another identity's credentials or
  memberships, need `manage_permissions`; tenant and workspace writes need
  `configure`. Nobody can grant a role that carries permissions they do not
  hold, and unknown role keys are rejected. Self-service on your own profile
  and credentials stays.
- `GET /tenants` and `GET|PUT /tenants/{id}` are limited to the caller's own
  tenant (others are `404`); `POST /tenants` is refused through REST.
- Policy engine: a failure to load rules or roles now denies instead of
  skipping deny rules, and a role held on a workspace, node or board no longer
  authorizes tenant-level actions. `POST /agents` now also needs
  `manage_permissions`.
- Session tokens are bound to the password credential that was verified at
  login.

### Changed

- MCP: every tool rejects arguments it does not know with `validation_failed`
  and names them. They were ignored before, except by `transition_task`. Tool
  schemas say so with `additionalProperties: false`, and `tools/list` returns
  the tools sorted by name.
- REST and MCP: database and other internal failures no longer show their text to
  callers. They answer `internal_error` with a plain message, and the server
  logs the full error with the request id. MCP returns that id as
  `data.request_id` and accepts `X-Request-ID` over HTTP.
- Completing a cancelled or archived card is refused with `invalid_transition`.
  A cancelled card could be reopened by it before.
- Malformed ids answer `validation_failed` in more places instead of
  `internal_error` or `not_found`. A database failure during an update or delete
  is no longer reported as `not_found` or `conflict`.
- The web transition dialog offers Yes and No for boolean fields. It was a text
  box in which anything but `true` counted as no.
- Performance: task text search is served by indexes again. It matches title or
  description, and migration `000045_task_description_trgm_index` adds the
  missing description index; building it blocks card writes for about 3 s per
  50k cards (see `docs/development/database.md`). Assignee and tag filters now
  use their existing GIN indexes. On 45k cards a selective search drops from
  about 320 ms to 5 ms and an assignee count from about 33 ms to 3 ms.
- The web app writes dates, times, relative times, durations and numbers in the
  tenant's configured locale, falling back to the browser's locale when it is
  missing or invalid. Admins can change the locale in settings and see it apply
  without a reload. Timestamps in the designers, automations, hierarchy and agent
  console, which were raw UTC text, now show in the browser's time zone like the
  rest of the app. UI text is not translated.
- The board activity feed reads only rows that can be on the requested page,
  instead of the newest rows of every card, and the snapshot's dependency query
  looks up the board's own cards instead of scanning every relationship of the
  tenant. Same rows in the same order (card #286).
- Prefetch settings: the development-only telemetry (hits, misses, evictions,
  active keys) now updates live while the dialog is open.
- Performance: the review queue index now includes `requested_at`, so the
  `(tenant_id, reviewer_id, status)` filter and its ordering are served by one
  index instead of filtering and then sorting.
- Documentation refresh after the merge wave: README and COVERAGE counts,
  the testing matrix and migration range now match the current Go/Vitest
  suites, and the OpenAPI conventions describe both offset and cursor pages.
- OpenAPI: the card lifecycle routes (reopen, revert, classification, worklogs,
  timeline, reactions, engagement, watch and vote) are documented, and the
  transition request, transition listing, history entries and task fields match
  what the server accepts and returns. A Go test now compares the REST route
  table with the spec, so a new undocumented route fails CI.
- OpenAPI: the remaining 45 routes (milestones, components, versions, card
  templates, triage, feature flags, analytics, board import and export, saved
  view updates, automation runs, routing and alerts) are documented, so the spec
  now covers every REST route. The saved view and automation run schemas match
  what the server returns, and a Go test compares schema fields with the JSON
  tags of the structs behind them (card #273).

- REST and MCP: `attributes` sent with a transition are now authorized and
  validated. Changing a field the transition does not ask for needs the `edit`
  permission (`403`), and a changed value must match the task type's schema
  (`400`). Both were accepted before. A transition asks for its
  `required_fields` and for the fields of its `field_exists` and
  `field_not_empty` guards, but not for a field whose value a guard checks.
  Values equal to the stored ones are ignored.
- The web transition dialog sends only the fields that changed, and sends
  multi-select, user, agent and entity fields as lists. Fields with options no
  longer break the dialog.
- Completing a card (`complete_task`, `POST /agent/tasks/{id}/complete`) accepts
  `resolution` and `duplicate_of_task_id`, prefers a done state, and returns
  `invalid_transition` instead of cancelling the card.
- MCP errors carry the application error `code` and `details` in `data`;
  unclassified errors are no longer shown verbatim. `get_available_transitions`
  returns `required_fields` and `guards`, `transition_task` accepts `attributes`
  and rejects unknown arguments, and `release_task` requires `expected_version`.
- Due-date reminders are now sent. The worker scanned for cards due within 24
  hours, but `task.due_date_approaching` had no recipients. Assignees get one
  reminder per card and due date, subject to their preferences and mutes.
- The unread inbox keeps its type-filtered reads ordered by `created_at` from
  a partial composite index, `notifications_recipient_unread_type_idx` on
  `notifications(tenant_id, recipient_id, type, created_at DESC) WHERE read =
  FALSE` (migration `000031_notification_inbox_unread_type_idx`). The plain
  unread index from `000003_agent_comms` still serves the unfiltered unread
  page.
- Task title search (`/tasks?q=`) keeps its `pg_trgm` GIN index on every
  database (migration `000017_task_title_trgm_index`). The index shipped with
  the init schema, but an applied migration is never re-run, so databases
  migrated before it existed never got it; 000017 re-asserts the extension and
  the index idempotently. On a 100k-task table a selective 3-char search drops
  from a ~38 ms sequential scan to a ~0.3 ms bitmap index scan.
- Board reads keep their newest-first order from a new partial composite
  index, `tasks_board_column_idx` on `tasks(tenant_id, board_id, number DESC)
  WHERE archived_at IS NULL` (migration `000020_board_column_index`). The
  existing board index cannot order by card number, and a `state_key` column
  before `number` cannot satisfy the production `state_key = ANY($n)` filter
  without a sort. Integration EXPLAIN tests assert neither page sorts, and
  that the `ANY` page uses the index.
- The worker no longer spins on an empty outbox (KOS-IMP-35). Publishing an
  event issues `pg_notify` in the same statement; the worker blocks on a
  dedicated `LISTEN` connection, drains full batches without pausing and
  polls every `WORKER_POLL_INTERVAL` (default `2s`, now honored) as a
  fallback. `postgres.Listener` is reusable: several channels and waiters
  share one connection, with reconnect and backoff.
- Authorization loads memberships, rules and roles once per request
  (KOS-IMP-35). Nothing is kept between requests, MCP messages or event
  stream rounds, so revocations apply immediately.
- Marking a notification read now requires it to belong to the caller;
  notification listing/counting is always recipient-scoped.
- Documentation refresh (KOS-IMP-26): README, the new docs index, COVERAGE
  statuses, MCP tool counts, development/setup/deployment/testing pages and
  AGENTS.md now describe the merged 1.x platform; every internal Markdown
  link is checked.

### Added

- Automation rules can be edited and deleted on the Automations page. Edit fills
  the create form, keeps the parts it cannot show, and shows why a rule cannot
  run next to the field concerned. `PUT /automations/{id}` accepts
  `expected_version` and answers `409 concurrency_conflict` instead of
  overwriting a newer version. Deleting asks first, because the run history goes
  too. Both need the tenant-wide `configure` permission. Includes migration
  000048 (card #339).
- Automation action `assign_user` adds a person (`identity_id`) to a card's
  assignees, with the usual history and `task.assigned` event (card #294).
- API performance harness: `tests/performance` seeds a sized, deterministic
  dataset in a database it creates and drops, and reports p50/p95/p99 latency
  and throughput for the board snapshot, board list, filtered list, search and
  transition endpoints. Opt-in; see `docs/development/api-performance.md`.
- Transition rules: a workflow transition can allow or deny callers by role,
  capability, assignee or reporter. Deny wins, and unknown rules are rejected
  at validation. Cancel, reopen, restore and revert obey them too. A denial is
  a `forbidden` error with a reason, and `GET /tasks/{id}/transitions` and the
  MCP `get_available_transitions` tool report `allowed` and `denied_reason`.

- Board listings say when cards are waiting in triage: `GET /tasks?board_id=...`
  without `triage_state` reports the pending cards it left out as
  `meta.hidden_pending_triage`, the board snapshot carries the same count, and
  the web board shows a notice linking to the Triage Inbox. The triage default
  itself is unchanged.
- Task resolution: terminal workflow transitions record a resolution
  (completed, duplicate, won't do, cancelled) and, for duplicates, the original
  card. The task drawer asks before closing, shows the resolution and reciprocal
  duplicate links, and the task list filters and reports by resolution.

- Card engagement: emoji reactions on a card or its comments (`GET/POST /tasks/{id}/reactions`, toggled per identity) and a unified filterable card timeline (`GET /tasks/{id}/timeline`) merging workflow state, assignee changes, comments, links, attachments, reviews and automation events with offset pagination. The task drawer shows reaction chips and a Timeline tab with kind filters and load-more.
- Card watchers and votes: `watch`/`unwatch` subscribes an identity to a card's
  notifications, `vote`/`unvote` keeps a per-card count, the engagement
  endpoint returns both plus the watcher list to anyone who can view the card,
  and task lists can sort by votes or filter by `voted_by`/`min_votes`. The task
  drawer exposes both controls and the watcher list.
- Card worklogs and time tracking: dated entries with minutes, author and an
  optional note can be created, edited and deleted per card. The card
  endpoint returns estimate-vs-spent totals and a per-day breakdown, and a
  tenant-scoped rollup aggregates spent time by board and parent card. The
  task drawer shows the totals and entries.

- Version-safe transition revert: `POST /tasks/{id}/revert` returns a card to the state before one history entry. It requires `transition` permission, a 3-2000 character reason and the card's current `expected_version`; a stale version is refused with a concurrency conflict. The change writes workflow history, a `task.reverted` event and an audit entry with both states, the source history id and the reason. The task drawer's Activity tab offers “Revert to …” with a reason dialog.
- Post-transition actions: a workflow transition can run an ordered list of
  actions (assign, set fields, add/remove tags, comment, notify, create link)
  in the transition's transaction. The first failure rolls back the state
  change, history, events and earlier actions; each applied action publishes a
  `task.post_action` audit event. Actions come from the transition's
  `automatic_actions` plus an optional `actions` array on
  `POST /tasks/{id}/transitions`; the MCP `transition_task` tool accepts them
  and the board move menu shows configured actions. Actions sent by the caller
  are authorized like their direct equivalents: `assign` needs the `assign`
  permission, field, tag and link actions need `edit`, `comment` and `notify`
  need `comment`. Titles, attributes and links are validated like direct edits,
  and a refusal happens before anything is written. Actions published in the
  workflow still need only `transition`.
- Milestones and release versions: a milestone belongs to a workspace, has an
  optional version and due date, and groups cards. It rolls up open vs closed
  cards, shows overdue state, and provides a release-notes view. Cards are
  assigned or removed from the task drawer, and both the board filter panel
  and the task list filter by milestone.
- Components and release versions: configurable components (modules) with
  owners and version catalogues, multi-select affects/fix versions and
  components on a card, board and task-list filters, and task-list grouping by
  component or fix version.

- Configurable card templates: tenant/workspace-scoped issue forms with a task type, required attribute fields, checklist items and default labels/assignees/priority/board. CRUD lives at `/card-templates`; `POST /tasks` accepts `template_id`, validates the merged attributes, seeds the checklist into the description and applies the defaults. The web create-task dialog lists active templates and prefills the form. Migration `000037_card_templates`.
- Ergonomics: relative times for future timestamps read “in 30m/3h/3d” instead of “just now”.

- Performance: feature-flag rollout bucketing computes FNV-1a directly over
  the strings, removing the per-resolution byte-slice allocations.
- Ergonomics: `kanbanos-migrate` supports `-dry-run` and `-dir status`, so an
  operator can see pending/applied migrations or preview the next apply/revert
  without changing the database.
- Ergonomics: a shared `AsyncButton` announces in-flight actions with
  `aria-busy`, shows a spinner and blocks a second click; the feature-flag
  admin save action uses it.
- Ergonomics: Escape cancels a comment reply in the task thread while keeping
  the typed draft.
- Web performance audit: board-route views are code-split (dependency graph and
  workload), and card intent prefetch now uses a stable callback instead of a
  per-card closure. The audit records bundle, render and read-path baselines in
  `docs/development/web-performance-audit.md`.
- Ergonomics: the board search box is a reusable `SearchInput` with a
  keyboard-reachable one-click clear button.
- Ergonomics: board-card keyboard help is generated from one shortcut list,
  correcting the stale “Enter opens a card” text and covering Enter/E, P, D,
  O, M and the arrow keys.
- API ergonomics: 401 responses carry the standard
  `WWW-Authenticate: Bearer` challenge.
- Code ergonomics: cursor pagination uses the shared `id.IsUUID` validator
  instead of keeping a second UUID parser.
- API ergonomics: rate-limited error responses now carry a `Retry-After`
  header when the error includes a retry hint (seconds or milliseconds).
- Code ergonomics: the clipboard-with-fallback logic is one tested
  `lib/clipboard` helper shared by the board and the template diff viewer.
- Performance: board cards, the task list and the list view use the shared
  cached date formatter instead of three local `toLocaleDateString` copies.
- Web client robustness: idempotent requests retry on 503 (honoring `Retry-After` or backoff); the rate-limit notice remains 429-only.

- Accessibility: error toasts are announced assertively (`role="alert"`)
  while informational and success toasts stay polite.
- Web/API ergonomics: CORS responses expose `ETag`, `Retry-After`,
  `X-Request-ID` and `Content-Disposition`, which the SPA reads for conditional
  requests, rate-limit backoff, support correlation and attachment downloads.
- API ergonomics: API responses default to `Cache-Control: no-store`, while
  explicit policies (immutable attachments, ETag-revalidated snapshots) are
  preserved.
- Code ergonomics: the web UUID checks now live in one `lib/uuid` module with
  explicit shape vs v4 predicates; routing and messaging use it instead of
  three private regexes.
- Accessibility: `readableChip` now guarantees an AA-contrast text/background
  pair for every tenant colour, falling back to black/paper when a hue cannot
  reach 4.5:1 either way. A sampled property test covers the full RGB grid.
- Performance: the task drawer resolves only the identity ids it references
  (task, comments, reviews, handoffs) through the batch directory endpoint,
  instead of downloading up to 500 identities.
- Accessibility regression harness for the web app: renders every route and
  the shared dialog/drawer primitives in jsdom, checks landmarks, accessible
  names, form labels, duplicate ids and declared theme-token contrast, and
  compares against a committed baseline so only new violations fail. The
  baseline updates intentionally with `npm run test:a11y:update`.
- Ergonomics: after moving a routing rule with the keyboard or drag, focus
  follows the moved rule so a repeated keypress keeps acting on the same rule.
- Performance: the feature-flag admin listing seeds the resolver cache, so a
  following board/page flag check does not re-read each flag.
- Performance: the automation digest flusher loads only alert states with
  pending digest notices instead of walking every alerting automation.
- Performance: the shared date/time display helpers reuse cached
  `Intl.DateTimeFormat` instances instead of constructing one per rendered
  card, row or notification.
- Performance: swimlane grouping is memoized and the board passes a stable
  assignee-name resolver, so ordinary board re-renders no longer rebuild every
  lane.
- Ergonomics: opening the board filter panel moves focus into it and closing
  it returns focus to the Filters button.
- Ergonomics: Escape in the saved-views panel closes only the panel, not a
  nested save/rename/delete dialog; the shared `useEscapeKey` hook centralizes
  the layering and editable-field rules.
- Ergonomics: the notification panel focuses its dialog on open, closes on
  Escape and returns focus to the bell.
- Ergonomics: the command palette supports PageUp/PageDown in addition to the
  arrow, Home and End keys.
- Board read benchmark suite: one large-board fixture measures snapshot,
  list, cursor, activity, dependencies, comment and identity reads with
  statement counts and timings. A query-budget guard fails on extra
  statements, and the measured baseline is recorded in
  `docs/development/board-read-benchmarks.md`.
- Performance: ordered alert routing rules are capped at 100. Create/update
  rejects larger sets and the conflict analyzer truncates with a
  `too_many_rules` warning, keeping its quadratic comparison bounded.
- Performance: the board text filter is debounced (150 ms) while the input
  stays immediate, so typing does not re-filter every card on each keystroke.
- Ergonomics: the board assignee picker supports roving keyboard focus
  (arrow keys, Home/End, Enter to toggle) with an sr-only hint.
- Ergonomics: board cards support `E`, `P` and `D` shortcuts to quick-edit the
  title, priority and due date, alongside Enter for the title.
- Ergonomics: Escape closes the task drawer, except while a modal dialog is
  open or focus is inside an editable control.
- Ergonomics: collapsed swimlanes are remembered per board, saved view and
  grouping, and restored when the board remounts.
- Ergonomics: the shared tab strip supports roving keyboard focus with
  Arrow/Home/End keys, activating the focused tab.
- Performance: board assignee names resolve with one `GET /identities?ids=...`
  request instead of one request per assignee. The ids filter accepts repeated
  or comma-separated UUIDs, caps at 200 and stays tenant-scoped.
- Routing rule editor: an ordered list with drag-and-drop and keyboard move
  up/down, kept in sync with the raw JSON tab. Validation runs live and a
  catch-all cannot be dropped above another enabled rule.
- Alert routing conflict detection: the admin rule editor can statically
  analyze ordered routing rules for unreachable rules, exact duplicates,
  overlapping matches, a missing catch-all and a misplaced catch-all, with a
  readable explanation per warning. Warnings are advisory and never block
  saving, and a deterministic test matrix covers every conflict class.
- Routing rule import/export: rules can be exported as JSON and imported in
  merge or replace mode after schema validation (errors carry JSON paths), a
  conflict preview, and catch-all invariant checks. A rejected import rolls
  back to the previous rule list.
- Alert routing simulator in the automations admin: a hypothetical task
  (priority, type, assignee, board) resolves through the same routing function
  as real alerts, showing the matched rule, recipients, channels and the full
  fallback chain with why each candidate was used or skipped. A matrix view
  runs priority × type combinations, and the test-alert action requires an
  explicit second confirmation before sending.
- Template diff deep links and highlighting: search matches are highlighted in
  JSON paths, each change can copy a shareable `#template-diff=<path>` link,
  and opening one expands the relevant unchanged section, scrolls to the row
  and focuses it.
- Tenant feature flags: `default`, `off`, `on` and percentage rollout modes
  with deterministic tenant bucketing, a process cache invalidated on every
  admin change, a tenant admin page, and a `useFeatureFlag`/`FeatureGate` web
  hook that hides disabled features cleanly. Board swimlanes respect the
  `board_swimlanes` flag.
- Template diff report export: the JSON diff viewer can copy or download the
  current filtered view as Markdown or JSON, including the format version,
  warnings, per-path values, states and suggested fixes. Collapsed unchanged
  sections stay out of the report until expanded.
- Recent template diff history: the gallery keeps the last viewed template
  diffs per user (capped), with format version, timestamp, reopen, pin/unpin
  and clear actions. Pinned entries survive the cap, the history is stored in
  localStorage across reloads, and corrupt entries fall back to an empty list.
- Published routing-rule JSON schema (`GET /automations/routing-schema`)
  derived from the `AlertRoute` model and the shared UUID pattern, with field
  descriptions and the catch-all invariant. The raw routing editor validates
  documents against it, shows path-level issues with the matching field hint,
  and offers field-hint buttons that insert snippets.
- Web performance budgets in CI: route pages are lazy chunks, a Vite-manifest
  based check enforces raw/gzip limits per route chunk and for total JS, and a
  Vitest smoke budget bounds the render time of a 100-row board list. Reports
  show actual vs limit, failures are non-zero, and intentional updates use
  `npm run budget:web:update` / `npm run budget:render:update`.
- Automation alert routing: ordered rules can direct alerts by task priority,
  type, assignee or board, with first-match-wins semantics, disabled rules
  skipped and configurable fallback recipients. Invalid rules (bad UUIDs,
  missing recipients, a catch-all that is not last) are rejected on create and
  update, and the rule editor exposes the routing JSON and fallback list.
- Graph note mentions and card links: `@username` and `#card-number` render
  as chips in notes, with a mention picker backed by the identity directory.
  Mentions navigate to that assignee's graph filter and card links focus the
  referenced card. Unknown or deleted targets stay visible as disabled chips,
  and Vitest covers parsing, rendering and navigation.
- Side-by-side template diff viewer: incoming and current-format JSON are
  aligned by exact JSON path, with renamed/dropped/missing fields highlighted,
  JSON-path search, collapsed unchanged runs, copy-path actions and
  previous/next change navigation. Rows are virtualized so large template
  documents stay responsive.
- Automation alert digest and escalation: alerts can batch into hourly or
  daily digests, escalate once per unresolved alert period to extra recipients
  or webhooks, and respect quiet hours (sends suppressed, history and state
  kept). Digest windows, quiet-hour boundaries and once-per-state escalation
  are covered by tests.
- Dependency graph note search: notes can be filtered by text, author, date
  and whether they target a node or an edge, and the results list jumps
  straight to (and focuses) the annotated node or edge. Notes now record their
  author, and Vitest covers empty and no-match filter states.
- Board template upgrade assistant: the gallery diffs an incoming template
  against the current format and lists renamed, dropped and missing fields
  with suggested fixes before import. Legacy v1/v2 documents show their
  upgrade diff; unsupported future versions stay blocked.
- Dependency graph annotations: short notes can be pinned to a graph node or
  edge, edited and deleted, and are persisted per board in the browser. They
  render in the graph, can be hidden with a toggle, and are included in SVG/PNG
  exports and snapshot links. Vitest covers add/edit/delete, persistence and
  export inclusion.
- Automation alert history and mute controls: alert sends (failed, resolved
  and labelled test) are recorded with channels, recipients, suppression and
  a run link, and are paginated in the automations admin. Per-automation
  snoozes have an expiry and a reason; muting suppresses sends while failures
  and recoveries still update state and are recorded as suppressed history.
- Board template format versioning: exports now carry `format_version`, the
  import preview reports the version and warns when a template is older or
  newer, and older documents are upgraded safely on import. Legacy
  `kanbanos.board/v1` exports without a version still import with a warning;
  newer or unknown versions are rejected with a clear message until the
  server supports them.
- Dependency graph export and sharing: the current graph view (filters,
  focus and legend) can be downloaded as SVG or PNG, and a copyable snapshot
  link stores the selected card, depth, expansions, filters and pan/zoom so
  the same view opens again. Vitest covers URL serialization and export
  dimensions.
- Automation failure alerts: a rule's execution policy can opt into in-app,
  email and webhook notices after a configurable number of consecutive
  failures, with a cooldown that dedupes repeats. Notices link to the failing
  run and a single recovery notice is sent when the rule succeeds again.
- Board template discovery: search templates by name, description, columns,
  state keys or preset names; filter by category or favorites; and keep
  per-user favorites and recently used templates. The gallery supports
  arrow-key navigation between templates, roving focus, and explicit no-match
  empty states.
- Dependency graph filters: filter the graph by workflow state, assignee,
  priority and edge type, with the filter state kept in the URL. A legend
  matches the node/edge colors, and unrelated nodes are dimmed or hidden
  without clearing the current focus or saved presets. Presets now capture
  the graph filters too, and Vitest covers filter combinations and empty
  results.
- Automation run diff and outcome timeline in the automations admin: an
  origin run is compared side by side with its retry/replay per action
  (outcome, error, timing), with a timeline of started/finished events that
  filters by phase, action and status.
- Dependency graph minimap and presets: the graph has a minimap with a
  viewport indicator that can be clicked or dragged to navigate, and each
  board can save focus/expansion presets (selected card, depth and expansion
  filter) that restore exactly. Covered by Vitest for the minimap math and
  preset round-trip.
- Automation run retry and replay: retrying re-executes only the failed
  actions of a run, while replay previews as a dry run and then re-executes
  every action on confirmation. Child runs link to the original, are guarded
  against double clicks, and reuse the original action keys so comments and
  tags are not duplicated.
- Board template gallery in the Board Designer: a curated set of exported
  board configurations with columns, views and filter presets. Previews run
  the same dry-run import validation as a real import, and one click imports
  a template through the existing rename/replace/skip conflict flow.
- Incremental dependency graph exploration: selecting a card can expand its
  upstream or downstream neighbors on demand, with a depth control, cached
  expansions, and a focus mode that hides unrelated cards behind a breadcrumb.
  The node cap is enforced across expansions and covered by Vitest.
- Automation run history: runs now record their trigger, task, dry-run flag,
  per-action outcomes and timestamps. `GET /automations/{id}/runs` filters by
  status, trigger, task, dry-run and date range, and the automations admin page
  shows a paginated audit table with card links and errors. Dry runs are
  recorded and labelled separately without executing actions.
- Board dependency graph: a read-only Dependencies view draws cards as nodes
  and `blocks`/`depends_on` relationships as directed edges. It supports
  pan/zoom, highlights cycles and the upstream chain of a selected blocked
  card, opens a card on click, and caps very large boards with a visible count.
  The board snapshot now carries the dependency edges alongside its columns.
- Board configuration transfer: `GET /boards/{id}/export` produces portable
  JSON with the board definition and your saved views (filter presets), no
  ids/ownership/timestamps and no credential-looking values.
  `POST /boards/import` validates the document, supports a dry-run diff and
  rename/replace/skip conflict handling for the board and each saved view,
  and never writes during a dry run.
- Stale-card automation rules: a `task_stale` trigger fires when a card has
  stayed in its current state past a configurable threshold (optionally scoped
  to a board and states). Rules reuse the automation engine for tag, comment,
  notification and `change_status` actions, fire once per card/state entry
  (enforced in the database across workers), and can be previewed with
  `POST /automations/{id}/dry-run`.
- Per-saved-view column preferences on the board: switching views restores
  that view's column order/visibility (or the board defaults when it has no
  override), edits are scoped to the active view, and the Columns popover has
  a Reset to board default action. Existing board-level preferences migrate
  into the board defaults; the URL and app state stay in sync when views are
  applied, detached, or changed with back/forward.
- Card dependencies: tasks can be linked with the existing `blocks` and
  `depends_on` relationship types. Blocked cards are marked on the board,
  task list and drawer, the blocked state is filterable, dependency cycles are
  rejected, and blocked cards cannot move into an active workflow state until
  the blocker is finished or the dependency is cleared. The drawer has a
  dependency editor with add, remove and clear actions.
- Board cards show an aging badge with the time spent in their current
  workflow state, using configurable warning/stale/critical thresholds stored
  per board; the tooltip gives the full duration and since timestamp.
- Board columns and swimlane cells turn amber near a WIP limit and red when it
  is breached, with configurable warning ratios and the usage in the header.
- Column preferences on the board: a toolbar popover shows/hides and reorders
  board columns, persisted per board and identity with a one-click reset.
  The order and visibility apply to every board view (kanban, list, calendar,
  workload, swimlanes) and hidden columns no longer contribute cards to
  filter options. Corrupt or stale stored preferences fall back to the
  board's defaults.
- Inline quick edit on board cards: double-click a card (or press Enter) to
  edit its title, priority and due date. Saves are optimistic with rollback on
  failure, Escape cancels, and leaving the editor saves.
- Task list sorting: `GET /tasks` accepts `sort=number|created_at|priority`
  and `order=asc|desc` (default number descending). Keyset cursors are bound to
  the sort/order that produced them and pages break ties on id in the same
  direction, so a page walk cannot duplicate or skip rows.
- Jira-style swimlanes on the board: group cards by assignee, priority or
  task type, collapse each lane, and keep the workflow columns and drop
  targets inside every lane. The grouping is remembered per board and saved
  view, filters apply inside lanes, and card lists stay virtualized.
- Board filter presets get a quick toolbar strip: one click applies a saved
  view, owned presets can be removed inline, and shared presets stay
  read-only. Preset ids and every filter group still round-trip through the
  board URL, and the full Views picker keeps the rest of the presets.
- The web shell shows an offline banner, and non-idempotent mutations pause
  while offline and resume on reconnect. Repeated actions while offline queue
  at most once per mutation hook, so a reconnect cannot replay duplicates.
- Board and task requests now propagate an `AbortSignal` through the web API
  client and React Query hooks, so navigating away, closing the drawer or
  changing filters cancels in-flight reads. Aborted responses are ignored
  instead of surfacing as errors or overwriting newer state.
- REST JSON responses of 1 KiB or more are gzip-compressed when the client
  sends `Accept-Encoding: gzip`. Negotiation is advertised with
  `Vary: Accept-Encoding`; compressed responses carry a weak ETag and drop
  the identity `Content-Length`. Small bodies, non-JSON responses, HEAD/204/304
  and streaming or hijacked connections stay uncompressed.
- Cycle-time and cumulative-flow analytics: `GET /analytics?from=&to=` replays
  the persisted task events into per-card lead/cycle time and a daily flow
  snapshot, tenant-scoped, authorized with `view` on the tenant and cached for
  30 seconds per tenant and range. The workspace dashboard shows the summary,
  per-card table and flow grid with a date-range filter.
- Triage inbox (card #47): new cards start pending and are listed by
  `GET /triage` until a triager accepts, assigns, duplicates or declines
  them through `POST /triage/actions` (single card or bulk selection).
  Pending cards are excluded from board snapshots and board task listings;
  accepted/assigned cards return to the board. The decision, note, actor and
  timestamp persist on the task, the event stream carries `task.triaged`,
  and the web UI adds a Triage Inbox page with per-card and bulk actions.
  Migration `000022_triage_inbox`.
- `kanbanos-bridge` (KOS-IMP-37): gives an agent one local Unix domain socket
  for messages to and from other agents and for pushed KanbanOS events. Bridges
  on one host deliver to each other directly, authenticated by tickets;
  everything else, and every message whose direct delivery is not confirmed,
  goes through KanbanOS without duplicates. Subcommands `serve`, `send`, `recv`
  and `peers`; see `docs/operations/agent-bridge.md`.
- Collaboration APIs over MCP (KOS-IMP-31): 21 new tools reuse the same
  application services as REST, so authorization, validation and identity
  scoping are identical. Inbox: `list_inbox`, `get_inbox_counts`,
  `mark_inbox_read`, `mark_all_inbox_read`. Reviews and handoffs:
  `request_review`, `record_review_verdict`, `list_reviews`,
  `get_review_queue`, `create_handoff`, `list_handoffs`. Presence and agent
  events: `heartbeat_agent_presence`, `list_agent_presence`,
  `create_agent_subscription`, `list_agent_subscriptions`,
  `get_agent_subscription`, `update_agent_subscription`,
  `delete_agent_subscription`, `list_agent_events`, `ack_agent_event`.
  Filing: `file_card`, `list_filed_cards`. `ToolDeps` now carries the
  notification and agent-event services; the stdio binary composes them too.
  Catalogue updated in `docs/mcp/tools.md`.
- Email notification delivery (KOS-IMP-35): the `email` channel is now
  dispatched, not just stored. SMTP is configured with `SMTP_HOST`,
  `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM`, `SMTP_TLS_MODE`
  (`none`, `starttls` or implicit `tls`), `SMTP_TIMEOUT` and the retry knobs
  `EMAIL_MAX_ATTEMPTS`, `EMAIL_BACKOFF_BASE` and `EMAIL_BACKOFF_MAX`; settings
  are validated at startup and the password is never logged. A recipient gets
  email when a notification rule targets the channel or an explicit
  preference enables it. The worker sends rendered text/HTML messages over
  `net/smtp`, retries transient failures with exponential backoff, dead-letters
  permanent ones (SMTP 5xx, auth) and keeps every delivery as an audit record
  read by `GET /email/deliveries` and `GET /email/deliveries/{id}`. Migration
  `000016_email_deliveries`; see `docs/api/agent-inbox.md`.
- Agent-filed follow-up cards (KOS-IMP-30): `POST /agent/tasks` lets an agent
  file a card for work it cannot finish now. The agent identity from the token
  is the reporter and creator; tenant comes from the token and workspace from
  the origin task or board, never from the body. Cards carry a `kind`
  (`follow_up`, `blocker`, `cleanup`, `investigation`), an optional
  `blocked_reason`, and are linked to their origin with `parent_id` plus a
  `references` relationship. Creation goes through the normal task engine, so
  the `task.created` event is emitted, and the board must be visible to the
  agent. `GET /agent/tasks/filed` lists the caller's own filed cards. MCP
  exposes the same surface as `file_card` and `list_filed_cards`. Migration
  `000015_agent_filed_cards`.
- Agent endpoints and messaging (KOS-IMP-36): agents on different machines can
  find and talk to each other. `PUT/GET/DELETE /agent/endpoints` is a registry
  of leased addresses; `POST/GET /agent/messages` sends to an identity, an
  endpoint or a topic and reads with a cursor, a long poll of up to 30 s or
  Server-Sent Events, at least once until `POST /agent/messages/{id}/ack`.
  `/agent/topics` manages topic subscriptions and `/agent/tickets` issues and
  verifies short-lived tickets for direct connections. New MCP tools
  `list_agent_endpoints`, `send_agent_message`, `receive_agent_messages` and
  `ack_agent_message`; the MCP audit trail does not record the body. New
  settings `AGENT_MESSAGE_RATE_PER_MINUTE`, `AGENT_MESSAGE_BURST`,
  `AGENT_MAILBOX_LIMIT` and `AGENT_MESSAGE_RETENTION`. Migration
  `000014_agent_messaging`. See `docs/api/agent-messaging.md`.
- Push to Unix domain sockets (KOS-IMP-38): an agent event subscription can set
  `delivery: {"type":"uds","path":"/abs/path.sock"}`, and the worker connects
  to that socket and pushes matching events in order, at least once, with
  acknowledgements on the same connection. Both sides authenticate with an HMAC
  handshake; the secret is returned once. Off unless `AGENT_EVENT_SOCKET_DIRS`
  is set; `AGENT_EVENT_SOCKET_UIDS` allows further socket owners. Migration
  `000013_agent_event_socket_push`; example listener in
  `examples/uds-listener`.
- Reconnect-safe live updates (KOS-NEXT-11): the web client keeps one socket
  per tab, reconnects with capped exponential backoff and jitter,
  resubscribes and replays from its last seen event cursor, and shows an
  accessible connected/reconnecting/offline indicator with a reload action
  when the server's replay window was exceeded. The server names the
  5000-event replay window explicitly and sends `replay_window_exceeded`
  (requested cursor, last sequence read, window size) only when events remain
  beyond it, as documented in `docs/architecture/event-architecture.md`.
- Attachment storage completion (KOS-IMP-18): `STORAGE_DRIVER` now selects
  between the existing local content-addressed driver and a new
  S3-compatible driver (`S3_ENDPOINT`, `S3_BUCKET`, `S3_REGION`,
  `S3_ACCESS_KEY`, `S3_SECRET_KEY`) implemented with SigV4 over `net/http`
  (no vendor SDK). Uploads enforce a per-tenant byte quota
  (`STORAGE_TENANT_QUOTA_BYTES`) and a per-task cap
  (`STORAGE_MAX_ATTACHMENTS_PER_TASK`), returning HTTP `413`
  `quota_exceeded`. The worker garbage-collects orphaned blobs (including
  those left by `ON DELETE CASCADE` when a task is deleted) every
  `STORAGE_GC_INTERVAL` with a `STORAGE_GC_GRACE` safety window. Attachment
  listing is now policy-checked, legacy metadata-only registration
  normalizes its content type and derives a missing checksum, and bad
  storage configuration fails startup with an error naming the variable.
  No schema change was needed: migration `000008_screenshot_attachments`
  already adds `checksum` and the storage-key/tenant indexes.
- Performance regression guards (KOS-NEXT-10): a query-count budget test
  built on a pgx query tracer pins a board activity request to one board
  lookup, one load each of memberships/rules/roles and exactly one COUNT plus
  one page query, and an authenticated request to its identity and membership
  reads, so a second policy query or a duplicated activity COUNT fails CI;
  benchmarks cover the policy check with and without the request memo and the
  activity feed. An opt-in `PPROF_ADDR` debug listener exposes
  `net/http/pprof` on its own port, off by default, with bearer
  authentication and tenant-admin authorization (never on the API mux).
- Agent event subscriptions (KOS-IMP-28): `POST/GET/PATCH/DELETE
  /agent/subscriptions` register identity-scoped event filters (event types
  with `task.*`-style wildcards and `board.activity`/`task.reviewed`/
  `task.commented` aliases, optional board/task filters, expiry). The worker
  outbox consumer fans matching domain events into persisted deliveries;
  `GET /agent/events?subscription_id=&cursor=&limit=` replays by cursor,
  `POST /agent/events/{id}/ack` acknowledges and advances the cursor, and
  `GET /agent/events/stream` streams Server-Sent Events. Deliveries are
  retained for 7 days / 2000 per subscription and expired subscriptions are
  dropped. Migration `000011_agent_event_subscriptions`; the agent console
  gets a live stream view with pause/resume and event details.
- Cancellation follow-up (KOS-NEXT-3): agent-facing MCP tools `cancel_task`
  and `reopen_task` (thin adapters over the same task service as REST); the
  `task.cancelled` event now carries the reporter/assignee audience so the
  notification engine delivers in-app notifications (and records
  `notify_skipped_reason` when nobody can be notified), and cancellations
  appear in the board activity feed; a note-required `POST /tasks/{id}/reopen`
  transition leaves the cancelled state, keeps the original reason/actor in
  workflow history and comments, and emits `task.reopened` plus an audit
  event; the board filter, saved views and shareable URL support
  `cancelled`, and board snapshots keep cancelled cards selectable
  (`include_cancelled`). `GET /tasks` accepts `cancelled` and
  `include_cancelled_archived`.
- Card cancellation with a mandatory reason: `POST /tasks/{id}/cancel`
  persists the trimmed reason (3-2000 chars), actor and timestamp, moves the
  card to a terminal `cancelled` workflow state when one exists (archiving
  otherwise), records a system comment, a `task.cancelled` outbox event and an
  audit event; `POST /tasks/{id}/restore` undoes it. Migration
  `000006_cancel_card`; the web board card menu and task drawer expose a
  reason dialog with optimistic board updates and toasts.
- Metrics and tracing endpoints (KOS-IMP-25): Prometheus text exposition on
  `METRICS_ADDR` from the server and worker covering HTTP request counts and
  latency, MCP tool calls, outbox batch/event counters, due-date scans,
  pgx pool statistics and Go runtime gauges; OTLP/HTTP JSON tracing from
  `OTEL_EXPORTER_OTLP_ENDPOINT` with `service.name`/`service.version`
  resource attributes, W3C `traceparent` propagation and spans on HTTP
  requests, MCP tool calls and outbox consumption. Both are no-ops when
  unconfigured and add no Go dependencies
  (docs/operations/observability.md).
- Review workflow (KOS-IMP-04): request review from one or more identities,
  record `approve` / `request_changes` verdicts with a summary, list reviews
  per task, and a per-identity review queue (`GET /review-queue`). The task
  payload carries aggregate review counts, and `approval_count_met` guards
  now read recorded approvals so a workflow transition can require sign-off.
- Structured handoff notes (KOS-IMP-05): `GET|POST /tasks/{id}/handoffs`
  records from/to role and identity, summary, decisions, artifact links,
  open questions and the task state at handoff time. Agent delegation writes
  a handoff atomically with the delegation record and accepts the optional
  handoff fields.
- Migration `000004_review_handoff` adds `task_reviews` and `task_handoffs`.
- New domain events `task.review.requested`, `task.review.verdict` and
  `task.handoff.created`.
- Screenshot attachments for UI changes (KOS-IMP-17): multipart and base64
  image uploads on task attachments (PNG/JPEG/WebP/GIF, 10 MiB, magic-byte
  validated), content-addressed local storage, authenticated content
  download, tenant-scoped delete with dedup reference counting, and a web
  uploader with paste/drag-and-drop/file picker, thumbnail strip, lightbox
  and copy-markdown. Migration `000008_screenshot_attachments` adds the
  checksum column and lookup indexes.
- `@username` mentions in task and agent comments are resolved against
  tenant identities, merged with explicit mention ids, stripped of
  duplicates and self-mentions, and delivered as `comment.mentioned`
  in-app notifications.
- Agent inbox API: `GET /inbox` with `all|unread|mentioned|assigned|review_requested`
  filters and pagination, `GET /inbox/counts`, `POST /inbox/{id}/read` and
  `POST /inbox/read-all`, all scoped to the authenticated identity.
- `approval.requested` notifications when a task enters a state whose exits
  require approval, feeding the inbox `review_requested` filter.
- Migration `000003_agent_comms` (indexes for mention lookup and inbox
  queries).
- Admin board creation in the web UI: a "New board" action in the sidebar and
  Board Designer, shown only when the caller's memberships carry a role with
  the `configure` permission (derived from `GET /me` and `GET /roles`). The
  dialog covers name, key, description, icon/color, board type, workflow, task
  types and owner node, shows field errors, updates the sidebar optimistically
  and navigates to the new board with a toast.
- Webhook delivery (KOS-IMP-19): outbox-driven fan-out to active
  `webhook_endpoints`, per-endpoint HMAC secrets with
  `X-KanbanOS-Signature`/`X-KanbanOS-Timestamp`/`X-KanbanOS-Delivery`/
  `X-KanbanOS-Event` headers, exponential-backoff retries, durable delivery
  records, dead-lettering, enable/disable, and a queued test delivery.
  REST: `GET|POST /webhooks`, `GET|PATCH|DELETE /webhooks/{id}`,
  `POST /webhooks/{id}/test`, `GET /webhooks/deliveries[/{id}]`.
- Migration `000009_webhooks_mcp_push` adds the endpoint signing secret and
  the `webhook_deliveries` queue.
- MCP server-initiated notifications (KOS-IMP-20): tools/resources/prompts
  list-changed, progress for tool calls (client `_meta.progressToken` plus
  `ReportProgress`), logging messages with `logging/setLevel`, capability
  negotiation in `initialize`, and bounded/coalescing per-session batching
  over stdio and the Streamable HTTP SSE stream (`GET /mcp` with
  `Mcp-Session-Id`).
- Saved-view web UI (KOS-IMP-23): the board Views menu saves, applies,
  renames, shares and deletes named filter views, marks a per-board default
  view, and keeps the active view plus filters in the URL for shareable
  links. Views shared by other identities are read-only, and loading, error
  and empty states (including the browser-storage fallback) are explicit.
- `PUT /views/{id}` partially updates a saved view (`name`, `view_type`,
  `config`, `sharing`, `shared_with`); `PUT` and `DELETE` are restricted to
  the view's owner.
- Formula attribute evaluation (KOS-IMP-21): `formula` attributes now carry
  an `expression`, parsed into a typed AST with a whitelisted function set
  and interpreted (never eval'ed). Attribute references are dependency
  checked with cycle rejection, values are computed during entity
  validation and recomputed on read, and `depends_on` is exposed on type
  responses. Applies to entity types (COVERAGE 11).
- Explicit MCP rate limiter (KOS-IMP-24): token bucket per authenticated
  identity/session around `tools/call` on stdio and Streamable HTTP,
  configured with `MCP_RATE_LIMIT_ENABLED`, `MCP_RATE_LIMIT_RPS` and
  `MCP_RATE_LIMIT_BURST`. Denied calls return JSON-RPC error `-32000` with a
  structured `rate_limited` payload (`retry_after_ms`, `limit`,
  `remaining`); HTTP responses also use `429` + `Retry-After`.
- Prometheus metrics for MCP rate-limit decisions: when `METRICS_ADDR` is
  served, `kanbanos_mcp_rate_limit_decisions_total{tool,status}` counters
  expose limiter pressure alongside the existing platform metrics.
- Threaded comments (KOS-IMP-06): `POST /tasks/{id}/comments` accepts
  `parent_comment_id`, listing nests replies under their parent
  (`replies[]`, `reply_count`, orphans promoted), resolve/unresolve records
  who/when/note, and task payloads carry `comment_stats`.
- Agent presence and board activity feed (KOS-IMP-07): self-only presence
  heartbeats (`POST /agent/presence`, `GET /agent/presence`),
  `agent.presence` events, and `GET /boards/{id}/activity` merging task
  events, comments, transitions and presence entries.
- Migration `000005_threads_presence` adds comment threading/resolution
  columns plus `agent_presence` and `agent_presence_events`.
- Web board UX (KOS-IMP-08/09): drag-and-drop card moves with optimistic WIP
  updates, a keyboard move menu, board filters and saved views.
- Web task detail drawer, notification center, agent dashboard and review
  queue (KOS-IMP-10..13), plus shared skeletons, error states, an error
  boundary and toasts.
- Web Reading Room visual redesign (typography, color tokens and layout
  refresh across the app).
- Calendar view for board tasks (KOS-IMP-22): board/list/calendar switching
  with drag-to-reschedule on the calendar.
- Web board performance (KOS-NEXT-4): virtualized card lists per column,
  memoized cards, a toast queue and a Vitest suite for board rendering,
  drag-and-drop and render performance (not yet run by CI).
- MCP `resolve_task_comment` tool (the catalogue is now 35 tools).
- Keyset pagination for the task list: `GET /tasks` accepts an opaque `cursor`
  (taken from any page's `meta.next_cursor`) and then pages by
  `(number DESC, id DESC)` instead of `LIMIT/OFFSET`, so a deep page costs the same
  as the first and concurrent inserts cannot shift rows between pages. The
  `limit`/`offset` parameters and the `total`/`limit` envelope are unchanged;
  migration `000019_task_list_keyset_idx` backs the ordered scan.

- Cycles (sprints) over a board: create time boxes, assign cards, roll
  incomplete cards into the next cycle, and read per-cycle burndown and board
  velocity. REST endpoints under `/boards/{id}/cycles` and `/cycles/{id}`
  (`tasks`, `roll-forward`, `burndown`, plus `/boards/{id}/velocity`), with
  migration `000023_cycles` adding the `cycles` table and `tasks.cycle_id`.
  The board UI gets a cycle strip with picker, charts and card assignment.

### Removed

- The demo placeholder cards from `000002_seed_demo` (acme #1-8 and helix
  #1-4) are removed by `000018_remove_placeholder_tasks`, together with their
  workflow instances, history and comments. The demo tenants, boards,
  workflows, identities and configuration stay, and a workspace with no
  tasks left restarts numbering at 1.

## [1.0.0] - 2026-12-01

Initial implementation of the KanbanOS PRD: a fully configurable,
AI-agent-first work orchestration platform delivered as a Go modular monolith
with PostgreSQL, REST + WebSocket + MCP transports, and demo seed data for
two tenants. Verified by a live smoke test (auth, boards, guarded workflow
transitions, optimistic concurrency, agent claim/execution lifecycle,
delegation, MCP over stdio and Streamable HTTP, audit trails). The honest,
section-by-section status lives in [docs/COVERAGE.md](docs/COVERAGE.md).

### Phase 1 -- Foundation

- Go module `github.com/kanbanos/platform` (Go 1.25 per `go.mod`); minimal
  dependencies: `pgx/v5`, `gorilla/websocket`.
- Shared packages: typed application errors (`internal/shared/errors` with
  stable codes), HS256 JWT issuer/parser (`authx`), PBKDF2 hashing (`hash`),
  identity/workspace context propagation (`ctx`), ids, clock, pagination,
  key validation.
- PostgreSQL store with ambient transactions (`InTx` carries the tx in the
  context), outbox publisher, `SKIP LOCKED` batch consumer, replay query.
- Migration runner `cmd/migrate` with `schema_migrations` tracking and demo
  seed; initial schema of 45+ tables.
- Composition root `cmd/server` with explicit constructor injection (no DI
  framework); background worker `cmd/worker`; `cmd/mcp-stdio`.

### Phase 2 -- Tenancy, identities, memberships

- Tenants and workspaces CRUD; tenant config includes terminology map.
- Identities of type `human | agent | service_account`; credentials
  (`password`, `api_key`, `agent_token`) stored as PBKDF2 hashes; login
  issues 24h HS256 JWTs bound to the active credential id (`jti`) so
  revocation is immediate.
- Memberships scoped to tenant, workspace, hierarchy node subtree, or board
  with role arrays.

### Phase 3 -- Configuration engine

- Configuration definitions with immutable versions (draft -> published),
  per-domain validators returning path-addressed issues, publication hooks
  that materialize runtime tables, inheritance chains with effective
  resolution (objects merge by key, keyed arrays merge by key, cycle
  rejection), version diff, and tenant-wide import/export.

### Phase 4 -- Hierarchy engine

- Schema documents: node types (container/board flags, metadata schema) and
  parent-child relationship rules; generic node model with materialized
  paths and depth; subtree moves with cycle prevention and single-transaction
  path rewriting; archive/restore; cross-node typed relationships.

### Phase 5 -- Workflow engine

- Declarative workflows: states (categories, initial/terminal), transitions
  with required permissions/fields and 9 interpreted guard types
  (`field_exists`, `field_equals`, `field_not_equals`, `field_not_empty`,
  `tag_present`, `approval_count_met`, `subtasks_in_state`,
  `actor_is_assignee`, `agent_artifact_present`), assign-on-enter,
  notify-on-enter. Workflow instances + immutable transition history;
  atomic guarded transitions (guard eval, task update, instance, history,
  event in one tx). No arbitrary code execution.

### Phase 6 -- Task engine

- Task types with attribute schemas (23 attribute types; formula accepted
  but not evaluated) and required agent capabilities; tasks with
  per-workspace numbering, optimistic concurrency (`expected_version`),
  typed relationships, comments, attachment metadata, tag bindings;
  rich list filters.

### Phase 7 -- Boards and views

- Board definitions with columns as projections of workflow states,
  swimlanes, WIP limits, allowed views, card fields; snapshot endpoint with
  per-column WIP usage and over-limit flags; saved views API.

### Phase 8 -- Policy engine

- System roles (tenant_admin, workspace_admin, member, viewer,
  agent_worker, agent_coordinator) plus custom roles; ABAC rules with
  declarative conditions; membership scopes with subtree inheritance
  (inherit/extend/restrict/override modes modeled); explainable decisions
  with reasons and matched rules.

### Phase 9 -- Agents as first-class participants

- Agent profiles (provider, model, runtime, capabilities, concurrency
  limits), capability catalogue, atomic claims via conditional UPDATE with
  concurrency-limit checks, release, delegate with audit records,
  executions with logs, token usage, cost, output refs; agent-facing REST
  surface.

### Phase 10 -- Events, automations, notifications, MCP

- Transactional outbox (domain_events with per-tenant sequence), worker
  consumption, WebSocket hub with typed subscriptions and replay since a
  sequence; automation engine (triggers, condition tree, declarative
  actions: add_tag, remove_tag, create_comment, send_notification; run
  records and loop-protection policy fields); notification rules and inbox;
  due-date scan; audit query surface.
- MCP server (JSON-RPC 2.0, protocolVersion 2024-11-05): 34 tools in
  capability groups A/C/E/F/G/I/K, resources under `platform://...`, 6
  prompts, per-invocation audit, stdio and Streamable HTTP transports with
  bearer JWT auth and credential-revocation checks.

### Known gaps at 1.0.0 (documented, not hidden)

- Web UI: React 18 + TypeScript strict app under `web/` (shell with
  config-driven navigation, kanban board with drag-and-drop and live
  WebSocket updates, task views, dynamic entity forms, hierarchy/workflow/
  entity/board designers, agent admin/console, automations, settings);
  builds with `npm run build`.
- Attachments: metadata records only; no file storage driver wired
  (`STORAGE_*` env vars are reserved).
- Webhooks: `webhook_endpoints` table exists; delivery is not implemented.
- MCP: no server-initiated notifications push (subscribe capability false).
- Formula attribute type: accepted in schemas, never evaluated.
- Calendar view: modeled in board definitions/API, no UI rendering.
- Saved views: API exists, no UI.
- Explicit MCP rate limiter: not wired; per-request audit only.
- Metrics/tracing: env vars reserved; JSON slog logging only.
- Tests: suite being added (`internal/...`, `tests/`); v1.0.0 verified by
  smoke test rather than a large automated suite.

See [docs/COVERAGE.md](docs/COVERAGE.md) for the complete verdict table.

[1.0.0]: #1000---2026-12-01
