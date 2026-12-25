# MCP Setup

How to connect MCP clients to KanbanOS over stdio or Streamable HTTP, and
how to obtain the token both require.

## Prerequisites

- A running PostgreSQL with migrations + demo seed
  ([docs/development/setup.md](../development/setup.md)).
- The `kanbanos-mcp-stdio` binary (`make build`) or the API server with
  `MCP_HTTP_ENABLED=true`.
- `AUTH_SECRET` identical everywhere (the JWT signing key).
- A platform JWT for the calling identity (below).

## Obtaining the token

All MCP authentication uses a platform JWT (HS256, claims
`sub/tid/typ/jti/exp`) whose `jti` references an **active credential** row
(revocation applies -- see [authentication](../api/authentication.md)).

For a human or a quick demo, log in:

```bash
curl -s -X POST http://localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"tenant_slug":"acme","username":"alice","password":"password123"}'
# -> {"data":{"token":"<jwt>",...}}
```

For an agent identity (e.g. atlas):

1. Create an active agent credential:

```bash
curl -s -X POST http://localhost:8080/api/v1/identities/a2000000-0000-4000-8000-000000000001/credentials \
  -H "Authorization: Bearer $ALICE_TOKEN" -H 'Content-Type: application/json' \
  -d '{"type":"agent_token","name":"mcp"}'
# -> {"data":{"credential":{"id":"c100...","status":"active",...},"secret":"<shown once>"}}
```

2. Mint the JWT bound to that credential id. Today this uses the
   development helper (`scripts/mktoken`), because there is **no agent login
   or token-exchange endpoint yet** (tracked as a known gap in
   [docs/COVERAGE.md](../COVERAGE.md)):

```bash
go run ./scripts/mktoken "$AUTH_SECRET" \
  a2000000-0000-4000-8000-000000000001 \
  a0000000-0000-4000-8000-000000000001 \
  agent c1000000-0000-4000-8000-000000000011
```

Note: the agent_token credential stores a PBKDF2 hash of the random secret
it returned; that raw secret is **not** what you pass to MCP. What MCP wants
is the JWT above whose `jti` points at the credential row. The credential
must remain active (or revocation will reject the session).

## stdio

`cmd/mcp-stdio` flags (env fallbacks in parentheses):

| Flag | Env | Meaning |
|------|-----|---------|
| `-database` | `DATABASE_URL` | Postgres connection string |
| `-auth-secret` | `AUTH_SECRET` | JWT signing secret (required) |
| `-token` | `KANBANOS_TOKEN` | platform JWT for the calling identity (required) |

Run:

```bash
KANBANOS_TOKEN="<jwt>" ./bin/kanbanos-mcp-stdio \
  -database "postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable" \
  -auth-secret "dev-secret-change-me"
```

The process authenticates up-front (invalid token or revoked credential ->
exit 1), then serves JSON-RPC on stdout, reads requests from stdin, and
logs to stderr.

### Sample client config (Claude Desktop)

```json
{
  "mcpServers": {
    "kanbanos": {
      "command": "/home/you/kanbanos/bin/kanbanos-mcp-stdio",
      "args": [
        "-database", "postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable",
        "-auth-secret", "dev-secret-change-me"
      ],
      "env": {
        "KANBANOS_TOKEN": "<platform JWT for the calling identity>"
      }
    }
  }
}
```

(Or use `make mcp-stdio`, which runs the same binary via `go run` with the
Makefile's `DATABASE_URL`/`AUTH_SECRET` defaults -- but note it reads the
token from `KANBANOS_TOKEN`.)

## Streamable HTTP

Enable on the API server:

```bash
MCP_HTTP_ENABLED=true MCP_HTTP_ADDR=:8081 AUTH_SECRET=... ./bin/kanbanos-server
```

Endpoint: `POST /mcp`, header `Authorization: Bearer <jwt>`,
`Content-Type: application/json`. Single requests or JSON-RPC batch arrays
are accepted; responses are plain JSON. `initialize` returns an
`Mcp-Session-Id` response header; send it back on later requests.
`GET /mcp` with `Accept: text/event-stream` and `Mcp-Session-Id` opens the
server-notification stream (list-changed, progress, logging); `DELETE /mcp`
closes the session.

### initialize example

```bash
curl -s -X POST http://localhost:8081/mcp \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}'
```

```json
{"jsonrpc":"2.0","id":1,"result":{
  "protocolVersion":"2024-11-05",
  "capabilities":{"tools":{"listChanged":true},
                  "resources":{"subscribe":false,"listChanged":true},
                  "prompts":{"listChanged":true},
                  "logging":{}},
  "serverInfo":{"name":"kanbanos","version":"1.1.0"},
  "sessionId":"<generated>",
  "instructions":"KanbanOS is a configurable work orchestration platform. Agents discover identity, hierarchy, boards, and tasks via tools; all results respect the caller's authorization scope."}}
```

### tools/call example

```bash
curl -s -X POST http://localhost:8081/mcp \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/call",
       "params":{"name":"list_available_tasks",
                 "arguments":{"workspace_id":"b0000000-0000-4000-8000-000000000001"}}}'
```

Errors: HTTP 401 with `{"error":"..."}` for bad tokens; JSON-RPC error
objects (`-32600/-32601/-32602/-32603`) for protocol problems; tool/domain
failures come back as JSON-RPC errors with the application error code and
details in `data` (see [authentication](authentication.md) and [tools](tools.md)).

## Compose note

The docker-compose stack does **not** set `MCP_HTTP_ENABLED`, so MCP HTTP is
off there; stdio (pointing at the compose Postgres) or an env addition are
the options. See [docs/deployment/docker.md](../deployment/docker.md).
