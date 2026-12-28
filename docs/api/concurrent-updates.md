# Concurrent updates

Two people or agents can open the same record and both save it. This page lists
what each update in the REST API and MCP does then.

## Sending the version

Cards, tenants, workspaces and boards carry a `version` that every update
raises. Send the one you read as `expected_version`:

```bash
curl -s -X PUT .../api/v1/boards/b1000000-... \
  -d '{"name": "Dev team", "columns": [...], "expected_version": 3}'
```

If the stored version is no longer 3, nothing is saved:

```json
{"data": {"error": {"code": "concurrency_conflict",
  "message": "board was modified concurrently (expected version 3, current version 4)",
  "details": {"expected_version": 3, "current_version": 4,
              "timestamp": "2026-01-05T10:00:00Z",
              "field_diff": {"name": {"submitted": "Dev team", "current": "Development"}}}}}}
```

`field_diff` holds the submitted fields that differ from the stored ones. Read
the record again, put your change on top and save with the new version. The
version is compared in the statement that writes, so of two simultaneous saves
with the same version exactly one succeeds.

For tenants and boards `expected_version` is optional: without it, or with 0,
the save replaces whatever is stored. `PUT /tasks/{id}` requires it.

## Every update

"Version" means that the caller's version is checked. "Between read and write"
means that the server notices a change made while it handles the request, but
not one made since the caller read the record. "None" means that the last save
wins. An update that writes the whole row can also undo a simultaneous change to
fields it was not sent.

### Protected

| Update | Check | Lost without it |
| --- | --- | --- |
| `PUT /tenants/{id}` | Version, optional | Labels, locale, time zone or name saved by another administrator |
| Workspace update (service only, no route or tool) | Version, optional | Name and description |
| `PUT /boards/{id}` | Version, optional | Another person's columns, WIP limits, swimlanes or name |
| `PUT /tasks/{id}`, MCP `update_task` | Version, required | Any card field |
| `POST /tasks/{id}/revert` | Version, required | A newer state |
| `POST /triage/actions` | Version, optional; between read and write without it | Another triage decision |
| `POST /agent/tasks/{id}/claim` and `/release`, MCP `claim_task`, `release_task` | Version | Another agent's claim |
| `POST /tasks/{id}/transitions`, `/cancel`, `/reopen`, `/restore`; `POST /agent/tasks/{id}/complete`; MCP `transition_task`, `complete_task`, `cancel_task`, `reopen_task` | Between read and write | A simultaneous edit of the card |
| `POST /agent/executions/{id}/progress`, `/complete`, `/fail`; MCP `add_execution_progress`, `complete_agent_execution`, `fail_agent_execution` | The execution must still be open; requests of one agent wait for each other | A simultaneous progress line or result of the same execution |
| `POST /configurations/{id}/publish` | The version must still be a draft | A second publish of one draft |

### Not protected

These are left out of card #356 and are follow-ups, except automation rules,
which are card #339.

| Update | Check | What can be lost |
| --- | --- | --- |
| `PUT /automations/{id}` | None (card #339) | Another person's trigger, conditions, actions or alert policy |
| `PUT /configurations/{id}/draft` | None | Another person's whole draft document |
| `PUT /card-templates/{id}` | None | Any template field; the save replaces all of them |
| `PUT /milestones/{id}` | None | Version, description, due date, closing |
| `PUT /cycles/{id}` | None | Name, goal, dates, status |
| `PUT /components/{id}`, `PUT /versions/{id}` | None | Name and owner; name, release state and date |
| `PUT /hierarchy-nodes/{id}` | None | Name, description, metadata |
| `POST /hierarchy-nodes/{id}/move` | None | An earlier move of the same node |
| `PUT /entities/{id}` | None | Title, status or the whole attributes object |
| `PUT /tasks/{id}/classification` | None; does not raise the card's version | Components and versions set by someone else; all three lists are replaced |
| `PUT /tasks/{id}/worklogs/{worklogId}` | None | Date, minutes and note, when the author and an editor of the card both change them |
| `PUT /identities/{id}` | None | Display name, email, description, metadata |
| `PUT /agents/{id}` | None | Model, capabilities, limits, status |
| `PUT /feature-flags/{key}` | None | Another administrator's mode and percentage |
| `PATCH /webhooks/{id}` | None | URL, events, active |
| `POST /task-types`, `POST /entity-types`, `POST /tags` with an existing key | None | The earlier definition |
| `POST /boards/import` with `conflict: replace` | None, but it raises the board's version, so an open designer is refused afterwards | The board definition and views it replaces |

### Not needed

Only one identity edits these, or saving twice gives the same result:

- `PUT /views/{id}` and `PUT /saved-searches/{id}`: the owner's own record. The
  same person in two tabs can still overwrite their first save.
- `PATCH /agent/subscriptions/{id}`, `PUT /agent/endpoints`,
  `PUT /agent/topics/{topic}`, `POST /agent/presence` and the matching MCP tools
  (`update_agent_subscription`, `heartbeat_agent_presence`).
- `PUT /notification-preferences`, notification mutes, votes, watches, reactions.
- Marking inbox entries, events and messages as read; resolving a comment (REST
  and MCP); assigning a card to a milestone or cycle; revoking a credential or
  membership; archiving and deleting.
- Review verdicts, which are stored per reviewer.
