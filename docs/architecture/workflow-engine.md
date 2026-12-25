# Workflow Engine

Workflows (PRD 12) are configuration, not code. There is **no fixed task
status enum** anywhere in the platform (anti-pattern 34.2): the states a
task can be in, the transitions between them, and the rules guarding them
come from published workflow documents.

Code: `internal/application/workflow`, `internal/domain/workflow`
(`models.go` contains the guard catalogue and `EvaluateGuard`).

## Definitions

A workflow document:

```json
{
  "name": "Software Development",
  "initial_state": "backlog",
  "states": [
    {"key": "backlog", "label": "Backlog", "category": "open",
     "color": "#94a3b8", "is_initial": true, "sort_order": 0},
    {"key": "completed", "label": "Completed", "category": "done",
     "is_terminal": true}
  ],
  "transitions": [
    {"key": "submit_review", "from": "implementation", "to": "review",
     "label": "Submit for Review",
     "required_permissions": ["transition"],
     "rules": [{"effect": "allow", "type": "assignee"}],
     "required_fields": [],
     "guards": [{"type": "field_exists", "field": "pr_url"}],
     "assign_on_enter": {"user_ids": ["..."]},
     "notify_on_enter": ["..."],
     "audit_note": "PR submitted"}
  ]
}
```

State categories (`open | active | done | cancelled`) exist purely for
presentation (column coloring, rollups). Exactly one state is `is_initial`;
terminal states have `is_terminal`.

## Versioning

- Workflow documents live in the configuration engine (domain `workflow`)
  with immutable published versions; publication also snapshots into
  `workflow_definitions` for fast `(key, version)` lookups.
- Tasks pin `workflow_key` + `workflow_version` at creation. Transitions
  always validate against the pinned version, so an in-flight task is never
  reinterpreted by a later publish. History rows also record the version.

## Guard catalogue and evaluation semantics

Guards are declarative; `EvaluateGuard(g, GuardContext)` interprets them
and returns `(passed, humanReadableReason)`. No user code is ever executed
(PRD 12.3, anti-pattern 34.8). `GuardContext` is assembled from the task and
its surroundings:

```go
type GuardContext struct {
    TaskAttributes  map[string]any
    Tags            []string
    ApprovalsDone   int
    ApprovalsNeeded int
    SubtaskStates   map[string]int // state key -> count
    ActorID         string
    ActorIsAssignee bool
    Artifacts       []string
}
```

| GuardType | Config | Passes when | Failure reason (example) |
|-----------|--------|-------------|--------------------------|
| `field_exists` | `field` | attribute key present | `required field pr_url is missing` |
| `field_not_empty` | `field` | present and non-empty | `field pr_url must not be empty` |
| `field_equals` | `field`, `config` = value | attribute equals value | `field severity must equal major` |
| `field_not_equals` | `field`, `config` = value | attribute differs (or absent) | `field env must not equal prod` |
| `tag_present` | `config` = tag key | tag bound to task | `missing required tag approved` |
| `approval_count_met` | `config` = needed | done >= needed (or needed = 0) | `approvals: 1/2` |
| `subtasks_in_state` | `config` = state key | all subtasks in that state (vacuously true with none) | `2 subtasks not in state completed` |
| `actor_is_assignee` | -- | actor is among assignees | `actor must be an assignee` |
| `agent_artifact_present` | `config` = field (optional) | that attribute set, else >= 1 artifact | `agent artifact field demo_url is required` |

In addition to guards, a transition may declare `required_fields` (must be
present to transition) and who may execute it: see the next section. Anyone who
may execute a transition may fill in what it asks for while doing so: its
`required_fields` and the fields of its `field_exists` and `field_not_empty`
guards. Other attributes sent with it need the `edit` permission. So does the
field of a `field_equals` or `field_not_equals` guard, unless `required_fields`
lists it, because otherwise the caller could set the value the guard checks.

`approval_count_met` is fed by the review workflow (KOS-IMP-04): the task
engine fills `ApprovalsDone` with the number of recorded `approve` verdicts
(`task_reviews.status = 'approved'`) at guard-evaluation time. A repository
failure while counting fails the transition closed rather than counting
zero. Configure a guarded transition as:

```json
{"key": "complete", "from": "review", "to": "completed",
 "guards": [{"type": "approval_count_met", "config": 2}]}
```

Reviewers are asked via `POST /tasks/{id}/review-requests` and answer via
`POST /tasks/{id}/review-verdicts` (`approve` / `request_changes` with a
summary); `GET /tasks/{id}/reviews` and `GET /review-queue` expose the state.

Unknown guard types fail closed (`unknown guard type ...`), which is also
how validators catch typos at publish time.

## Who may execute a transition

Guards judge the task; `required_permissions` and `rules` judge the caller.
Both only narrow access: neither replaces the `transition` permission.

```json
{"key": "approve", "from": "review", "to": "completed",
 "required_permissions": ["approve"],
 "rules": [
   {"effect": "allow", "type": "role", "values": ["lead", "qa"]},
   {"effect": "allow", "type": "reporter"},
   {"effect": "deny",  "type": "assignee"}
 ]}
```

| Rule type | `values` | Matches when |
|-----------|----------|--------------|
| `role` | role keys, any one | the caller holds the role where it counts for the task, by the same [table](../api/authorization.md#membership-scopes) as permissions, including the node that owns its board |
| `capability` | capability keys, any one | the caller's agent profile has the capability (people have none) |
| `assignee` | none | the caller is among the task's assignees |
| `reporter` | none | the caller is the task's reporter |

Evaluation order:

1. The policy engine grants the caller the `transition` permission.
2. It also grants every entry of `required_permissions`.
3. Any matching `deny` rule denies, whatever the `allow` rules say.
4. If there are `allow` rules, at least one must match.
5. Otherwise the transition is allowed. Required fields and guards follow.

The order of the rules in the list does not matter, and a transition without
rules behaves as if the feature did not exist. The actor guard
`actor_is_assignee` still works; it fails with `invalid_transition`, not
`forbidden`.

Unknown effects or types, missing `values`, and `values` on `assignee` or
`reporter` are rejected when the configuration is saved, validated or
published. If such a rule is stored anyway, or the policy data cannot be read,
the transition is denied. Role and capability keys are not checked for
existence: a misspelled key in an `allow` rule locks people out, and in a
`deny` rule it denies nobody.

A denial is a `forbidden` error whose details carry `transition_key`, `reason`
and `matched_rules` (for example `deny:assignee`). Reasons describe the rule
and the caller, and never name the assignee or the reporter.

Every operation that changes a task's state applies the rules:

| Operation | What is checked |
|-----------|-----------------|
| transition (REST, MCP), agent completion | the transition itself |
| cancel, reopen, restore | the transitions configured between the two states; one that admits the caller is enough. If none is configured, the operation's own permission (`archive`, `restore`) decides, as before |
| revert | the same; if none joins the two states, one of the transitions leading into the target state must admit the caller |
| automation `change_status` | not checked in the worker: automations run as the system actor, and creating one needs the tenant-wide `configure` permission. Checked for the caller when a run is retried or replayed through the API |

A caller with the `assign` permission can become an assignee, so an `assignee`
rule expresses responsibility; use `role` or `required_permissions` for
separation of duties. The reporter is likewise chosen by whoever creates the
task.

## Instances and history

- `workflow_instances`: one row per task -- `workflow_key`,
  `workflow_version`, `current_state`, `entered_at`. Created atomically with
  the task in its initial state.
- `workflow_transition_history`: append-only rows `{from_state, to_state,
  transition_key, actor_type, actor_id, note, at, workflow_version}`.
  `GET /tasks/{id}/history` exposes it; it is the audit backbone for state
  changes.

## The transition operation

`task.Service.Transition` is the single state-change entry point (used by
REST and MCP alike):

1. Load task; policy check (`transition` action on the task resource), then
   the transition's `required_permissions` and `rules`.
2. Load the pinned workflow version; build `GuardContext`.
3. `ValidateTransition`: find the transition from the current state by key
   (or label; empty key picks the single available transition), check
   required fields, evaluate all guards. Failure -> `invalid_transition`
   with the failing reasons in details.
4. In **one transaction**: update task `state_key` and `version`, update the
   instance, append history, publish `task.transitioned` (and
   `task.completed` when the target is terminal), apply `assign_on_enter`
   and `notify_on_enter`.

`GET /tasks/{id}/transitions` lists the transitions out of the current state.
Each entry has `allowed`, and `denied_reason` when the caller may not execute
it; denied entries stay in the list. Guards and required fields are not
evaluated there, only when the transition runs.

## Independence from boards and columns

Boards **project** workflow states: a column declares `state_keys`
(e.g. `"in_progress": ["implementation"]`), and a card's column is derived
from its `state_key`. Workflows never mention boards; boards never own
states. Consequences:

- Many boards can visualize one workflow with different column groupings.
- A workflow can be republished without touching board definitions.
- "Dragging a card to a column" is, precisely, executing a transition whose
  target state maps to that column -- guards still apply (see
  [frontend](frontend.md#board-interactions)).

## REST surface

```
GET /api/v1/workflows                      (published list)
GET /api/v1/workflows/{key}                (latest published)
GET /api/v1/tasks/{id}/transitions
GET /api/v1/tasks/{id}/history
POST /api/v1/tasks/{id}/transitions        {transition_key, note}
```

Workflow configuration authoring goes through the configuration engine
endpoints (see [configuration engine](configuration-engine.md)).
