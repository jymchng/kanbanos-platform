# MCP Resources

MCP resources are read-only views over platform data, addressed by URIs
under the `platform://` scheme. Defined in
`internal/transport/mcp/resources.go`; served by `resources/list`,
`resources/templates/list`, and `resources/read`.

Capabilities: `subscribe: false`, `listChanged: true` -- resources are not
subscribed to individually, but the server can announce catalogue changes and
push progress/log notifications (see [overview](overview.md)).

## Static resources

| URI | Name | Description |
|-----|------|-------------|
| `platform://identity/me` | My Identity | The authenticated caller's identity and memberships. |
| `platform://workspaces` | Workspaces | Accessible workspaces. |

## Parameterized resources (templates)

| URI template | Name | Description |
|--------------|------|-------------|
| `platform://hierarchy/{node_id}` | Hierarchy Node | One hierarchy node with its type and metadata. |
| `platform://boards/{board_id}` | Board | A board definition with columns and workflow. |
| `platform://tasks/{task_id}` | Task | A task with state, assignees, and attributes. |
| `platform://tasks/{task_id}/activity` | Task Activity | Comments and workflow history of a task. |
| `platform://workflows/{workflow_key}` | Workflow | A published workflow definition. |

All resources return `mimeType: application/json` with the JSON document as
text content.

## Reading a resource

```json
{"jsonrpc":"2.0","id":10,"method":"resources/read",
 "params":{"uri":"platform://tasks/d1000000-0000-4000-8000-000000000001"}}
```

```json
{"jsonrpc":"2.0","id":10,"result":{"contents":[{
  "uri":"platform://tasks/d1000000-0000-4000-8000-000000000001",
  "mimeType":"application/json",
  "text":"{\"id\":\"d1000000-...\",\"title\":\"Implement MCP tool registry\",\"state_key\":\"review\",...}"}]}}
```

## Authorization and auditing

- Reads execute through the same application services as the equivalent
  tools, so the caller's identity, tenant scope, and authorization apply
  unchanged. Resources outside the caller's scope return errors
  (`not_found`), never partial data.
- Every `resources/read` is recorded in `mcp_resource_access` (uri, result
  `ok`/`denied`) via the audit recorder when running inside the API server
  process (stdio mode composes without the recorder -- see
  [authentication](authentication.md)).

## Extension point

Adding a resource means adding an entry to `StaticResources()` (or a new
template) plus a case in `readResource` that delegates to an application
service. There is deliberately no generic "read any table" resource.
