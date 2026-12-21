# Card Cancellation

Cancelling a card is a first-class lifecycle action, not a plain archive: it
records **why** the card was cancelled, **who** did it and **when**, and it is
reversible. Implemented in `internal/application/task` (service), the REST
transport, and the web UI.

## Endpoints

```
POST /api/v1/tasks/{id}/cancel    {"reason": "..."}
POST /api/v1/tasks/{id}/restore
```

Both return the updated task in the standard envelope. Cancellation metadata
is part of the task shape:

```json
{
  "data": {
    "id": "d1000000-...",
    "number": 42,
    "state_key": "implementation",
    "archived_at": "2026-12-21T17:20:00Z",
    "cancelled_at": "2026-12-21T17:20:00Z",
    "cancelled_by": "a1000000-...",
    "cancel_reason": "Superseded by #41",
    "cancelled_from_state": "implementation",
    "version": 8
  }
}
```

`POST /tasks/{id}/restore` clears the metadata, unarchives the card and, when
it had been moved to a workflow cancelled state, returns it to
`cancelled_from_state`.

## Validation

- `reason` is mandatory, trimmed, and must be 3-2000 characters
  (`MinCancelReasonLength` / `MaxCancelReasonLength`). Empty or whitespace-only
  reasons are rejected with `validation_failed`.
- A completed card (workflow state with category `done`, or any other terminal
  state) is rejected with `conflict`.
- A card that is already cancelled - by metadata or by sitting in a state with
  category `cancelled` - is rejected with `conflict`.
- An archived card must be restored before it can be cancelled.

## Authorization

Cancellation reuses the existing policy vocabulary instead of inventing an
ad-hoc rule:

- `cancel` requires the **`archive`** permission: cancelling removes a card
  from active work exactly like archiving, and it is the closest existing
  action.
- `restore` requires the **`restore`** permission.

In the seeded demo tenant `tenant_admin` and `workspace_admin` hold both
permissions while `member` holds neither; a tenant that wants members to
cancel cards grants `archive` to that role. Decisions come from
`policy.Enforcer` (`allowed`, `reason`, `matched_rules`) and a denial is
returned as `forbidden` with the explainable reason.

## State rules

1. If the published workflow defines a **terminal** state whose category is
   `cancelled`, the card is moved to that state. The matching configured
   transition key is recorded in workflow history when one exists,
   otherwise the history entry uses `cancel`. The transition's guards are
   intentionally **not** evaluated: cancellation is an administrative
   override guarded by the permission check, not a normal workflow step.
2. Otherwise (older workflows such as the seeded `software_dev`), the card is
   **archived** (`archived_at`) and keeps its cancellation metadata. This is
   the backward-compatible path - no workflow configuration change is needed.

## Persistence

Migration `000006_cancel_card` adds to `tasks`:

| column                 | type        | meaning                              |
|------------------------|-------------|--------------------------------------|
| `cancelled_at`         | timestamptz | when the cancellation happened       |
| `cancelled_by`         | text        | identity id of the cancelling actor   |
| `cancel_reason`        | text        | trimmed reason                       |
| `cancelled_from_state` | text        | workflow state before cancellation   |

A partial index `tasks_cancelled_idx` covers `(tenant_id, cancelled_at)` for
cancelled rows. The down migration drops the index and the columns.

## Side effects

Inside the same transaction as the task update:

- a **system comment** (`author_type = system`) with the reason is added to
  the card;
- a `task.cancelled` domain event (and `comment.created`) is written to the
  outbox, so boards refresh over WebSocket and automations can react;
- the REST handler records an **audit event** with action `cancel` and the
  reason in the `after` payload.

A restore writes a `task.restored` event.

## Frontend

`web/` exposes **Cancel card** in the board card menu and in the task drawer.
Both open a dialog that requires a reason, calls the endpoint, updates the
board optimistically (rolling back on error), and shows a toast. Cancelled
cards render with a red treatment, the stored reason, and a **Restore card**
action in the drawer. A manual checklist lives in
[`web/docs/cancel-card-checklist.md`](../../web/docs/cancel-card-checklist.md).
