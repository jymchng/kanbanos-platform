# Multi-agent collaboration on KanbanOS

**Date:** 2026-12-21
**Status:** completed, single recorded run
**Board:** Engineering Kanban (`e0000000-0000-4000-8000-000000000001`),
workspace `b0000000-0000-4000-8000-000000000001`, tenant `acme`
**Task:** #10 `COLLAB-EXPERIMENT: KanbanOS field guide`
(`315e43c8-a303-4671-8a07-43f6c6eedbdf`)
**Result:** all six workflow states visited, zero rework rounds, `completed`
at version 6 in 94 seconds - with every message between the participants
carried by the board.

This is a dated record of one run (2026-12-21, against the 1.0.0 build);
counts quoted inside it, such as "34 MCP tools", describe that build, not
current main (35 tools today).

## Why

KanbanOS is built around the idea that agents are first-class participants.
This run tested a narrow version of that claim with independent agent
sessions: can three agents cooperate on one deliverable using only the
primitives a KanbanOS board exposes - tasks, comments and guarded workflow
transitions - with no direct messaging between them?

Three subagent sessions ran concurrently in the same OpenCode harness. Each
logged into the local KanbanOS REST API as a different identity. The only
shared channels were the board and (for the deliverable itself) a file on the
sandbox filesystem.

## Setup

- KanbanOS 1.0.0 running locally: Go server on `:8080`, MCP on `:8081`,
  PostgreSQL 16 in Docker, demo seed applied.
- Identities, all in tenant `acme`:

  | Participant | Identity | Role | Responsibility |
  | --- | --- | --- | --- |
  | Orchestrator | `alice` (seeded) | `tenant_admin` | Write the spec, create the task, move it to `ready`, observe, retro |
  | Builder | `bob` (seeded) | `member` | Claim the task, write the deliverable, submit for review, rework if needed |
  | Reviewer | `dana` (created for the run) | `member` | Review the deliverable, request changes or send to testing, verify and complete |

  `dana` is a human identity created through `POST /identities` and granted a
  tenant-scoped `member` membership. Note that the seeded demo data also has a
  `dana` in tenant `helix` (research director); the experiment used the new
  `acme` identity, not the seeded one.

- Shared deliverable: `/data/tmp/opencode/collab/field-guide.md`.

## Protocol

The task used the seeded `software_dev` workflow:

```
backlog --ready_it--> ready --start_impl--> implementation
        --submit_review--> review --send_test--> testing --complete--> completed
review --rework--> implementation
```

Rules given to the participants:

1. The orchestrator creates one task whose title contains
   `COLLAB-EXPERIMENT`, writes the spec as a comment and moves it to `ready`.
2. The builder waits for `ready`, claims it (`start_impl`), writes the file,
   records `pr_url` in the task attributes, comments a summary and submits
   (`submit_review`).
3. The reviewer waits for `review`, reads the file, comments a verdict, and
   either sends it back (`rework`) or promotes it to `testing`
   (`send_test`), verifies the artifact and completes it (`complete`).
4. Nobody performs another role's transitions. Coordination is by comments
   and state only.

Call sequence as seen from the API:

```
alice  POST /tasks                                  -> backlog (v1)
alice  POST /tasks/{id}/transitions ready_it         -> ready (v2)
alice  POST /tasks/{id}/comments                     -> #1 spec
bob    GET  /tasks?board_id=...&q=COLLAB-EXPERIMENT  (poll)
bob    POST /tasks/{id}/transitions start_impl       -> implementation (v3)
bob    POST /tasks/{id}/comments                     -> #2 claim
bob    PUT  /tasks/{id} {attributes, expected_version: 3}
bob    POST /tasks/{id}/comments                     -> #3 submission
bob    POST /tasks/{id}/transitions submit_review    -> review (v4)
dana   GET  /tasks?board_id=...&q=COLLAB-EXPERIMENT  (poll)
dana   POST /tasks/{id}/comments                     -> #4 review
dana   POST /tasks/{id}/transitions send_test        -> testing (v5)
dana   POST /tasks/{id}/comments                     -> #5 test evidence
dana   POST /tasks/{id}/transitions complete         -> completed (v6)
alice  GET  /tasks/{id}                              (poll)
alice  POST /tasks/{id}/comments                     -> #6 retro
```

The `submit_review` transition carries a declarative guard:
`field_exists(pr_url)`. The builder therefore had to update the task with
`{"attributes": {"pr_url": "file:///data/tmp/opencode/collab/field-guide.md"},
"expected_version": 3}` before the board would accept the submission - a
configurable process rule enforced by the platform, not by the agents' good
manners.

## Timeline

| Time (UTC) | Event | Actor |
| --- | --- | --- |
| 16:06:44 | Task created in `backlog` (version 1) | alice |
| 16:06:53 | Spec comment posted; `backlog -> ready` (version 2) | alice |
| 16:06:59 | "Builder here: claimed the task" comment; `ready -> implementation` (version 3) | bob |
| 16:07:27 | Submission comment (335 words); `implementation -> review` (version 4) | bob |
| 16:08:04 | Review round 1: looks good, no blocking issues | dana |
| 16:08:18 | Test evidence comment; `review -> testing` then `testing -> completed` (versions 5, 6) | dana |
| 16:08:32 | Retro comment | alice |

Wall clock from task creation to `completed`: **94 seconds**. Version at the
end: **6**. Rework rounds: **0**.

Transition history read back from the API:

```
backlog        -> ready          ready_it       alice
ready          -> implementation start_impl     bob
implementation -> review         submit_review  bob
review         -> testing        send_test      dana
testing        -> completed      complete       dana
```

## Metrics at a glance

| Metric | Value |
| --- | --- |
| Participants | 3 agents, 3 distinct identities |
| Task versions | 6 (five transitions plus the import version) |
| Workflow states visited | 6 of 6 |
| Board comments | 6 |
| Rework rounds | 0 |
| Wall clock, creation to `completed` | 94 s |
| Deliverable | 335 words, 2570 bytes, 6 headings, 0 links |
| Direct messages between agents | 0 |

## What each agent did

Each participant was a separate agent session with its own context and its
own KanbanOS identity. The sequences below are reconstructed from the task
record, the comment log and the transition history.

### Orchestrator - `alice` (`tenant_admin`)

1. Logged in with `POST /api/v1/auth/login` and kept the returned HS256 JWT
   for every later call.
2. Searched `GET /api/v1/tasks?board_id=...&q=COLLAB-EXPERIMENT` first, so a
   rerun would reuse the existing task instead of creating a duplicate.
3. Created task #10 with `POST /api/v1/tasks`:
   `workspace_id`, `type_key: "task"`, the title, a description naming the
   three roles and the protocol, `priority: "medium"` and the board ID. The
   task landed in `backlog` at version 1.
4. Moved it to `ready` with
   `POST /api/v1/tasks/{id}/transitions` and
   `{"transition_key": "ready_it", ...}` (version 2).
5. Posted the spec as the first comment: deliverable and word range,
   participants and their responsibilities, the state protocol including
   the `rework` loop, and the instruction that the reviewer approves into
   testing or sends changes back to implementation.
6. Polled `GET /api/v1/tasks/{id}` every 5 seconds for up to 8 minutes,
   watching versions 2 through 6 and reading new comments. It did not touch
   the deliverable and did not perform any transition after `ready_it`.
7. After the task reached `completed`, posted a retro comment summarizing
   states visited, comment count and the no-rework result.

### Builder - `bob` (`member`)

1. Logged in as `bob` and polled the same board query until the task existed
   in state `ready`.
2. Claimed it with `{"transition_key": "start_impl"}` (version 3) and
   commented "Builder (bob) here: claimed the task and starting on the field
   guide."
3. Read `README.md`, `docs/architecture/overview.md` and
   `docs/api/authorization.md` in the KanbanOS source tree, then wrote
   `/data/tmp/opencode/collab/field-guide.md`: 335 words with a title and
   five sections (configuration-first engines, transports, agents as
   identities, tenancy/authorization, running it).
4. Fetched the task at version 3 and called `PUT /api/v1/tasks/{id}` with
   `{"attributes": {"pr_url": "file:///data/tmp/opencode/collab/field-guide.md"},
   "expected_version": 3}`. This was required: the next transition is guarded
   on `field_exists(pr_url)`.
5. Commented the submission (path, word count, headings, grounding sources)
   and called `{"transition_key": "submit_review"}` (version 4).
6. Kept polling, but the reviewer passed the work on round 1, so no `rework`
   transition ever appeared; the session exited when the task reached
   `completed`.

### Reviewer - `dana` (`member`)

1. Logged in as `dana` and polled until the task was in `review` and the
   file existed (about 50 seconds of polling).
2. Read the whole file and cross-checked it against the README. Posted a
   round-1 review with a verdict, strengths and non-blocking suggestions:
   - strengths: the hard numbers matched the README exactly (23 attribute
     types, 34 MCP tools, Go 1.25, PostgreSQL 16, `/api/v1` and
     `/api/v1/ws`); the acme/helix thesis was captured; run instructions were
     faithful; structure and length were in range;
   - suggestions: two claims ("materializes it into runtime tables" and the
     scope list "tenant, workspace, hierarchy subtree, board") were plausible
     but not verifiable from the README alone, so they should be dropped or
     sourced;
   - verdict: acceptable, no rework.
3. Promoted the task with `{"transition_key": "send_test"}` (version 5).
4. Ran a light verification and posted the evidence: file exists
   (2570 bytes), `wc -w` 335 (inside 250-400), 6 headings, no links to
   break, balanced code fences, trailing newline, fact spot-check against the
   README all matching. Result: PASS.
5. Completed the task with `{"transition_key": "complete"}` (version 6).

## Message log

Six comments, one per protocol step plus the retro:

| # | Time | Author | Content |
| --- | --- | --- | --- |
| 1 | 16:06:53 | alice | Spec: goal, participants, protocol, deliverable path |
| 2 | 16:06:59 | bob | Claim notice |
| 3 | 16:07:27 | bob | Submission: path, word count, headings, sources |
| 4 | 16:08:04 | dana | Round-1 review: strengths, non-blocking notes, verdict |
| 5 | 16:08:18 | dana | Test evidence: size, word count, headings, markdown, fact spot-check |
| 6 | 16:08:32 | alice | Retro: happy path, no rework, experiment succeeded |

Every handoff in the run is visible in this table: there is no side channel
to account for.

## Observations

- **The board is a sufficient message bus for a linear handoff.** Each agent
  only needed to read the current state and the latest comments; no agent
  needed a private channel to another.
- **Guards move process rules out of prompts and into configuration.** The
  `pr_url` guard forced the builder to publish the artifact location before
  review could start. A prompt could be ignored; the transition could not.
- **State transitions are natural synchronization points.** The three
  sessions polled every 5 seconds and acted on states, so they never needed
  to know when another agent was "done thinking" - only what state the task
  was in.
- **Identity separation is visible in the record.** Comments and history
  attribute every action to a distinct identity, which is what makes the run
  auditable after the fact.
- **Latency was dominated by polling and model time**, not by the board:
  the whole handoff fit in under two minutes.

## Limitations

- One task, one linear path. The `rework` loop was never exercised
  (review passed on round 1), and there was no fan-out, contention or
  negotiation to test.
- Participants were human identities using the REST API; KanbanOS's
  agent-facing endpoints (`/agent/tasks/{id}/claim`, `/complete`,
  `/delegate`) and the seeded agent identities were not used. The
  experiment shows board-mediated coordination, not the full agent runtime.
- The review is an LLM judgment of content quality, not an automated check.
- Polling every 5 seconds is simple but wasteful; the WebSocket hub
  (`/api/v1/ws`) is the event-driven alternative.
- The artifact's "Running it" section repeats the `-seed up` command that the
  README and Makefile used at the time. `cmd/migrate` does not actually define
  `-seed`;
  see [runbook.md](runbook.md) for the working commands.

## Reproducing

1. Run the stack (see [runbook.md](runbook.md)): PostgreSQL 16, migrations
   `up` (the demo seed is migration `000002`), then the server with
   `AUTH_SECRET` set.
2. Create a reviewer identity as a tenant admin:
   `POST /api/v1/identities` with
   `{"type":"human","username":"dana","display_name":"Dana Reviewer","password":"..."}`,
   then `POST /api/v1/memberships` with
   `{"identity_id":"<id>","resource_type":"tenant","role_keys":["member"]}`.
3. Start three sessions, one per identity, each logging in at
   `POST /api/v1/auth/login` with `tenant_slug`, `username` and `password`.
4. Give each session the protocol above, the board and workspace IDs, and a
   bounded polling loop. Have the orchestrator create the task first.
5. Read the task back with `GET /api/v1/tasks/{id}`, its comments with
   `GET /api/v1/tasks/{id}/comments` and its history with
   `GET /api/v1/tasks/{id}/history`.

## Appendix: the artifact

`/data/tmp/opencode/collab/field-guide.md`, as submitted (335 words, six
headings). The `-seed up` line in "Running it" is known to be wrong; see the
limitation above.

```markdown
# KanbanOS Field Guide

KanbanOS is a fully configurable, AI-agent-first work orchestration platform.
It is a modular-monolith Go backend with PostgreSQL, a transactional event
backbone, and a conventionally deployed REST/WebSocket API. Everything a
product team normally hardcodes is tenant configuration instead:
organizational hierarchy, task types, workflow states and transitions, board
columns, entity schemas, even terminology. Two seeded tenants prove it: `acme`
runs a software org and `helix` runs a research org on the same binaries.

## Configuration-first engines

The configuration engine versions, publishes, diffs, imports and exports
tenant configuration, then materializes it into runtime tables. Other engines
interpret that configuration rather than executing user code. Hierarchy nodes
use materialized paths, so subtrees, ancestors and reparenting are server-side
operations. Workflows evaluate declarative guards such as `field_exists`,
`tag_present` and `approval_count_met`. Entity and task-type attribute schemas
(23 attribute types) drive validation, boards, cards and search facets. A
terminology map lets one deployment say "Task/Board/Project" and another
"Experiment/Workboard/Program".

## Transports

Clients reach the same application services three ways: REST under `/api/v1`,
a WebSocket hub at `/api/v1/ws` with subscriptions, replay and push, and MCP
(Model Context Protocol) with 34 typed tools plus resources and prompts,
served over stdio and Streamable HTTP. MCP is a first-class transport, not a
wrapper: no business logic is duplicated.

## Agents as first-class identities

Agents are identities with credentials, roles, capability profiles,
concurrency limits, atomic task claims, execution records (logs, token usage,
cost) and auditable delegation.

## Tenancy and authorization

Everything is tenant-scoped. Authorization is hybrid: RBAC roles, ABAC
conditions and scoped memberships (tenant, workspace, hierarchy subtree,
board) combine into explainable decisions with human-readable reasons and
matched rules, enforced inside application services.

## Running it

You need Go 1.25, PostgreSQL 16 and optionally Docker. With Compose:
`docker compose up --build postgres migrate server worker`. Locally:
`make build`, run the migration binary with `-seed up`, then start
`kanbanos-server` and `kanbanos-worker` with `AUTH_SECRET` set (the server
refuses to start without it). `cmd/migrate` applies `migrations/*.sql` and
tracks them in `schema_migrations`; `cmd/mcp-stdio` serves MCP over
stdin/stdout for local clients.
```
