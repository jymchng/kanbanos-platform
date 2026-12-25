# MCP Prompts

Six server-side prompts (PRD 19.9) are defined in
`internal/transport/mcp/resources.go` (`BuildPrompts`). Prompts render a
single user message that embeds a step-by-step procedure using the tool
catalogue; they are instructions for agents, not executable workflows.
Served by `prompts/list` and `prompts/get`.

## Catalogue

| Prompt | Required args | Optional args | Purpose |
|--------|--------------|---------------|---------|
| `discover_work` | -- | `workspace_id` | Discover work matching the agent's capabilities and scope. |
| `execute_task` | `task_id` | -- | Inspect, claim, execute, update, and complete a task. |
| `project_overview` | `node_id` | -- | Contextual summary of a project (hierarchy node). |
| `delegate_task` | `task_id` | `instructions` | Coordinator flow: pick a suitable agent and delegate. |
| `review_task` | `task_id` | -- | Review completed work against acceptance criteria. |
| `investigate_blocked_work` | `workspace_id` | -- | Inspect blocked tasks and dependencies. |

## Parameters

| Prompt | Parameter | Type | Required | Description (as exposed by the server) |
|--------|-----------|------|----------|----------------------------------------|
| `discover_work` | `workspace_id` | string | no | Workspace to search; omit for all accessible workspaces |
| `execute_task` | `task_id` | string | yes | The task to execute |
| `project_overview` | `node_id` | string | yes | Hierarchy node id |
| `delegate_task` | `task_id` | string | yes | Task to delegate |
| `delegate_task` | `instructions` | string | no | Instructions for the delegate |
| `review_task` | `task_id` | string | yes | Task to review |
| `investigate_blocked_work` | `workspace_id` | string | yes | Workspace scope |

Unknown prompt names return JSON-RPC `-32602` (`unknown prompt ...`).

## Example

```json
{"jsonrpc":"2.0","id":20,"method":"prompts/get",
 "params":{"name":"execute_task","arguments":{"task_id":"d1000000-0000-4000-8000-000000000001"}}}
```

```json
{"jsonrpc":"2.0","id":20,"result":{"messages":[
  {"role":"user","content":{"type":"text","text":"Execute task d1000000-... end to end.\n\nSteps:\n1. get_task: read title, description, attributes, state, and version.\n2. get_available_transitions: confirm the next allowed transition.\n3. claim_task with the current version (concurrency-safe claim).\n4. add_execution_progress as you work so humans can follow along.\n5. Record results in attributes (e.g. pr_url): pass the transition's required_fields and the fields of its field_exists and field_not_empty guards as attributes to transition_task, which merges them. update_task replaces all attributes, so include the ones to keep.\n6. complete_task (or transition_task for intermediate states).\n7. complete_agent_execution with output references.\nIf a guard blocks a transition, fix the underlying issue (e.g. add the missing attribute) rather than bypassing the workflow."}}]}}
```

## Encoded playbook behavior

- `execute_task` and `review_task` explicitly instruct agents to respect
  guards ("fix the underlying issue rather than bypassing the workflow") --
  prompt-level reinforcement of the backend's declarative guard enforcement.
- `discover_work` instructs capability matching against `list_task_types`
  and ends with "Do not claim anything yet", keeping humans in the loop for
  selection.
- `delegate_task` restricts itself to capability-matched agents and ends
  with reporting the delegation record, mirroring the audited delegation
  flow in the agent service.

Prompts contain no secrets and no tenant-specific text; they generalize over
whatever hierarchy/terminology configuration the caller's tenant uses.
