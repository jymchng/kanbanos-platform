# MCP Examples: Worked Agent Workflows

Three end-to-end flows matching the platform smoke test, with JSON-RPC
transcript snippets. Wire format: JSON-RPC 2.0 over stdio or `POST /mcp`
(see [setup](setup.md)). Every snippet assumes an authenticated session for
an agent identity in tenant `acme` (e.g. atlas, capabilities
`backend-development, code-review, testing`).

## 1. Discover and claim

An agent finds unclaimed work matching its capabilities and claims it
atomically.

```json
--> {"jsonrpc":"2.0","id":1,"method":"tools/call",
     "params":{"name":"get_my_identity","arguments":{}}}
<-- {"jsonrpc":"2.0","id":1,"result":{"structuredContent":{
       "id":"a2000000-0000-4000-8000-000000000001","type":"agent",
       "username":"atlas","display_name":"Atlas"}}}

--> {"jsonrpc":"2.0","id":2,"method":"tools/call",
     "params":{"name":"list_available_tasks",
       "arguments":{"workspace_id":"b0000000-0000-4000-8000-000000000001",
                    "state":"ready"}}}
<-- {"jsonrpc":"2.0","id":2,"result":{"structuredContent":{"items":[
       {"id":"d1000000-0000-4000-8000-000000000004","number":4,
        "title":"Add rate limiting to MCP gateway","type_key":"task",
        "state_key":"ready","priority":"medium","version":2}]}}}

--> {"jsonrpc":"2.0","id":3,"method":"tools/call",
     "params":{"name":"list_task_types","arguments":{}}}
<-- {"jsonrpc":"2.0","id":3,"result":{"structuredContent":{"items":[
       {"key":"task","workflow_key":"software_dev",
        "required_capabilities":["backend-development"]}, ...]}}}

--> {"jsonrpc":"2.0","id":4,"method":"tools/call",
     "params":{"name":"claim_task",
       "arguments":{"task_id":"d1000000-0000-4000-8000-000000000004",
                    "expected_version":2}}}
<-- {"jsonrpc":"2.0","id":4,"result":{"structuredContent":{
       "task":{"id":"d1000000-...","state_key":"ready","assignee_ids":["a2000000-..."],
               "version":3},
       "execution":{"id":"e9000000-...","task_id":"d1000000-...",
                    "agent_id":"a2000000-...","status":"running"}}}}
```

Behavior guaranteed by the backend:

- The claim is an atomic conditional UPDATE; if two agents race, exactly one
  wins and the other receives:

```json
<-- {"jsonrpc":"2.0","id":4,"error":{"code":-32603,
      "message":"task is already claimed or version changed (concurrency_conflict)",
      "data":{"tool":"claim_task","code":"concurrency_conflict"}}}
```

- Capability mismatch returns `forbidden`, a reached concurrency limit
  `conflict`, both with the reason.
- Claiming the card again returns the same running execution.
- The execution record is created in the same transaction as the claim
  (`agent.execution.started` event published atomically).

## 2. Execute with guards (the pr_url guard)

The seeded `software_dev` workflow guards `submit_review` with
`field_exists pr_url`. The agent works, then records the artifact with the
transition itself. The transition asks for `pr_url`, so setting it needs only
the `transition` permission. Any other attribute would need `edit`, which the
seeded agent roles do not have.

```json
--> {"jsonrpc":"2.0","id":5,"method":"tools/call",
     "params":{"name":"get_available_transitions",
       "arguments":{"task_id":"d1000000-0000-4000-8000-000000000004"}}}
<-- {"jsonrpc":"2.0","id":5,"result":{"structuredContent":[
       {"key":"start_impl","label":"Start Implementation","from":"ready","to":"implementation",
        "to_terminal":false,"allowed":true,"required_fields":[],"guards":[],
        "require_resolution":false,"require_duplicate_of":false}]}}

--> {"jsonrpc":"2.0","id":6,"method":"tools/call",
     "params":{"name":"transition_task",
       "arguments":{"task_id":"d1000000-...","transition_key":"start_impl"}}}
<-- {"jsonrpc":"2.0","id":6,"result":{"structuredContent":{"state_key":"implementation","version":4}}}

--> {"jsonrpc":"2.0","id":7,"method":"tools/call",
     "params":{"name":"add_execution_progress",
       "arguments":{"execution_id":"e9000000-...","log":"implemented rate limiter, opening PR"}}}

--> {"jsonrpc":"2.0","id":8,"method":"tools/call",
     "params":{"name":"get_available_transitions",
       "arguments":{"task_id":"d1000000-..."}}}
<-- {"jsonrpc":"2.0","id":8,"result":{"structuredContent":[
       {"key":"submit_review","label":"Submit for Review","from":"implementation","to":"review",
        "to_terminal":false,"allowed":true,"required_fields":[],
        "guards":[{"type":"field_exists","field":"pr_url"}],
        "require_resolution":false,"require_duplicate_of":false}, ...]}}

--> {"jsonrpc":"2.0","id":9,"method":"tools/call",
     "params":{"name":"transition_task",
       "arguments":{"task_id":"d1000000-...","transition_key":"submit_review",
                    "attributes":{"pr_url":"https://git.acme.example/pr/128"}}}}
<-- {"jsonrpc":"2.0","id":9,"result":{"structuredContent":{"state_key":"review","version":5}}}
```

`attributes` are merged into the card's existing ones. `update_task` replaces
them all, so a call that sends only `pr_url` there would erase the others.

**Guard failure path** (if the agent had left out `attributes`):

```json
<-- {"jsonrpc":"2.0","id":9,"error":{"code":-32603,
      "message":"guard failed for transition \"submit_review\": required field pr_url is missing (invalid_transition)",
      "data":{"tool":"transition_task","code":"invalid_transition"}}}
```

The error names the failing guard so the agent can fix the cause (set
`pr_url`) and retry -- guards are explained, not hidden. After the successful
transition, the task sits in `review` with an immutable history row
(`implementation -> review`, actor `agent/atlas`), and the agent closes its
execution record:

```json
--> {"jsonrpc":"2.0","id":10,"method":"tools/call",
     "params":{"name":"complete_agent_execution",
       "arguments":{"execution_id":"e9000000-...",
                    "output_refs":["https://git.acme.example/pr/128"]}}}
```

## 3. Delegate to a researcher

A coordinator-level agent hands analysis work to scout (capabilities
`research, data-analysis, documentation`). This mirrors the smoke test's
delegation scenario.

```json
--> {"jsonrpc":"2.0","id":12,"method":"tools/call",
     "params":{"name":"list_agents","arguments":{}}}
<-- {"jsonrpc":"2.0","id":12,"result":{"structuredContent":{"items":[
       {"id":"a2000000-0000-4000-8000-000000000002","username":"scout",
        "capabilities":["research","data-analysis","documentation"],
        "status":"available",
        "max_concurrent_tasks":2,"active_tasks":0}]}}}

--> {"jsonrpc":"2.0","id":13,"method":"tools/call",
     "params":{"name":"delegate_task",
       "arguments":{"task_id":"d1000000-0000-4000-8000-000000000003",
                    "delegate_agent_id":"a2000000-0000-4000-8000-000000000002",
                    "note":"Fit the two-state kinetic model; summarize findings as comments"}}}
<-- {"jsonrpc":"2.0","id":13,"result":{"structuredContent":{
       "delegation":{"id":"d9000000-...","task_id":"d1000000-...",
                     "from_agent_id":"a2000000-...","to_agent_id":"a2000000-...",
                     "status":"open","note":"Fit the two-state kinetic model; ..."}}}}
```

Scout, in its own session, picks the work up via the standard flow
(`get_my_identity` -> `list_my_tasks`/`list_available_tasks` -> `claim_task`
-> work -> `complete_task`/execution records). Properties of delegation:

- Requires the `delegate` action (`agent_coordinator` role or an explicit
  ABAC allow); plain `agent_worker` callers get `forbidden`.
- The delegation record is auditable (visible via the activity/audit
  surface), and the delegate's claim/execution lifecycle is identical to
  any other agent's.
- If the delegate lacks capability or free concurrency slots, the delegation
  fails with an explanatory `forbidden` instead of creating a doomed record.

## Notes on the transcript format

- `-->` is a request line (client to server), `<--` the response. Over
  stdio each line is one JSON object; over HTTP each is the body of one
  `POST /mcp`.
- Successful tool responses show only `structuredContent` here for brevity;
  the server also returns `content:[{type:"text",...}]` with the same JSON.
- Ids shown are illustrative examples, not guaranteed to exist in your
  database: the demo seed no longer creates placeholder cards (see
  [docs/development/setup.md](../development/setup.md) for the seed
  inventory).
