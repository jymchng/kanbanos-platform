# MCP Authentication

How MCP sessions authenticate, how tenant context flows, how revocation
works, and what is honest about rate limiting.

Code: `internal/transport/mcp/protocol.go` (`AuthContext`, `handleHTTPPost`,
`ServeStdio`), `internal/shared/authx`, `cmd/mcp-stdio/main.go`.

## Session auth flow

**Streamable HTTP (per request):**

```
POST /mcp  Authorization: Bearer <jwt>
  1. authx.BearerToken extracts the token.
  2. authx.ParseToken verifies HS256 signature + expiry against AUTH_SECRET.
  3. Claims sub (identity), tid (tenant), typ (actor type) are required;
     typ defaults to "agent" if absent.
  4. If jti (credential id) is present, identity service
     CheckCredentialActive verifies the credential row is active --
     revocation is therefore immediate.
  5. The resolved identity is injected into the request context; every tool
     call in that request executes as that identity.
```

**stdio (per process):** `cmd/mcp-stdio` performs the same steps once at
startup using `KANBANOS_TOKEN` / `-token`. On failure the process exits
before serving (fail closed). The identity context is fixed for the whole
process lifetime; a client cannot switch identities mid-session.

`initialize` additionally returns a `sessionId`; the server tracks sessions
in memory (tenant/identity/createdAt). Session tracking is bookkeeping for
the JSON-RPC lifecycle -- authorization always re-derives from the token.

## Tenant context

The tenant comes from the `tid` claim, not from arguments. Services receive
`tenantID` from the context identity, and every repository query filters on
it. Consequences:

- An agent token for tenant `acme` can never read or mutate `helix` data,
  even by passing helix ids in tool arguments -- such rows are simply not
  found (`not_found`) or rejected (`tenant_mismatch` where explicitly
  checked).
- There is no cross-tenant tool parameter anywhere in the 62 tools; the
  workspace scope, when accepted, only narrows within the caller's tenant.

## Revocation via credential check

Because every HTTP request (and the stdio process start) re-checks the
credential referenced by `jti`:

- `DELETE /api/v1/credentials/{id}` revokes an agent's access on its very
  next request (HTTP) or kills the next stdio session.
- Expired credentials (ttl) and manually revoked ones behave identically.
- Tokens themselves expire after 24h (`exp`) even if their credential stays
  active.

## Rate limiting

- `tools/call` is bounded by an in-process token bucket per authenticated
  identity and transport session, shared by stdio and Streamable HTTP.
  Defaults: enabled, 50 tokens/s, burst 100; configure with
  `MCP_RATE_LIMIT_ENABLED`, `MCP_RATE_LIMIT_RPS`, `MCP_RATE_LIMIT_BURST`.
- Denied calls return JSON-RPC error `-32000` with
  `data.code = "rate_limited"`, `retry_after_ms`, `limit` and `remaining`;
  HTTP responses also carry `429` and `Retry-After`. Counters are exposed on
  `METRICS_ADDR` when configured.
- Automation-level run limits (`max_runs_per_hour`) are enforced separately.
- Every `tools/call` is also recorded in `mcp_tool_invocations` (tool name,
  arguments, status, error, duration) and every `resources/read` in
  `mcp_resource_access` (uri, result status), giving operators a complete,
  queryable trail independent of the limiter.

## Never trust tool arguments (PRD 19.4)

The security invariants enforced by the MCP adapter:

1. **Identity** always comes from the token context. No tool accepts
   `agent_id`-as-caller, `tenant_id`, or `user_id` parameters that would
   override it. (Where tools accept ids like `delegate_agent_id`, that is a
   *target*, validated by authorization, not an identity assumption.)
2. **Tenant** comes from `tid`; repositories scope every query.
3. **Authorization** is evaluated inside application services
   (`policy.Enforcer`-style checks), so both REST and MCP get identical
   enforcement; tools cannot bypass it by construction.
4. **Audit** records the true caller identity (`mcp_tool_invocations`), so
   even a misbehaving client cannot launder attribution.

## Practical checklist

- Use one JWT per agent identity; keep `AUTH_SECRET` consistent across
  server, worker, and stdio processes.
- Rotate agent tokens by creating a new credential and revoking the old one
  (`DELETE /credentials/{id}`); in-flight sessions die at their next check.
- For HTTP deployments behind a reverse proxy, terminate TLS there and keep
  `/mcp` unexposed publicly unless you intend agents to reach it; bearer
  auth is the only gate.
