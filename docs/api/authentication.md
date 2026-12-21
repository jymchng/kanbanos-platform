# Authentication

All transports (REST, WebSocket, MCP over stdio and HTTP) share one
authentication mechanism: **HS256 platform JWTs** issued by
`internal/shared/authx`, bound to revocable credentials stored as PBKDF2
hashes.

## Token claims

```
sub  identity ID            (required)
tid  tenant ID              (required)
typ  actor type: human | agent | service   (defaults per transport)
jti  credential ID          (enables revocation checks)
iat  issued-at (unix)       exp  expiry (unix, 24h)
scope  reserved claim
```

`IssueToken` signs `{"alg":"HS256","typ":"JWT"}` header + claims with the
`AUTH_SECRET`; `ParseToken` verifies signature and expiry. Only the standard
library is used.

## Login flow (humans)

```
POST /api/v1/auth/login
     {"tenant_slug":"acme","username":"alice","password":"password123"}
```

1. Tenant resolved by slug.
2. Identity loaded by username; must be `active`.
3. Every `password`-type credential of the identity is verified with
   `hash.VerifySecret` (PBKDF2-SHA256, 120000 iterations, per-credential
   salt, format `pbkdf2_sha256$<iters>$<salt>$<hash>`).
4. A 24h JWT is issued with `jti` bound to the identity's **active password
   credential**, so revoking that credential revokes the session.
5. An audit event `auth_event` is recorded (source `rest`, remote IP).

## Credential types

| Type | Used by | Storage | Verification path |
|------|---------|---------|-------------------|
| `password` | human login | PBKDF2 hash | `/auth/login` compares secret |
| `api_key` | service integrations | PBKDF2 hash of random secret | returned once at creation; transports authenticate with JWTs bound to the credential id |
| `agent_token` | agents | PBKDF2 hash of random secret | same as api_key |

`POST /identities/{id}/credentials {type, name, ttl_hours}` returns
`{credential, secret}` where `secret` is shown exactly once and never stored
in plaintext (prefix retained for display, e.g. `ak_atlas01`).

## How transports authenticate

Every transport parses the same JWT and then checks revocation:

```
Authorization: Bearer <jwt>
  -> parse + verify signature/expiry (authx.ParseToken)
  -> if jti present: identities.CheckCredentialActive(jti)
       (credential must exist and be status=active)
  -> build context identity {ID: sub, TenantID: tid, Type: typ}
```

- REST middleware: per request; adds `X-Workspace-ID` to context if sent.
- WebSocket: token via `?token=` query parameter at upgrade.
- MCP Streamable HTTP: per request via `Authorization` header.
- MCP stdio: once at process start from `KANBANOS_TOKEN` env or `-token`
  flag; the process exits if the token or credential is invalid.

Because the check hits the credentials table on **every** request, `DELETE
/credentials/{id}` revokes access immediately (PRD 29.2). Tokens also expire
after 24h regardless.

## Obtaining a JWT for an agent (current reality)

This is the part to read carefully:

- The **login endpoint issues JWTs only for password credentials** (humans).
- `POST /identities/{id}/credentials type=agent_token` mints and stores a
  PBKDF2 hash of a **random secret** -- it does not return a JWT. The
  transports do not accept that raw secret as a bearer token.
- What MCP/REST actually need is a JWT whose `jti` equals an **active
  credential ID** for the agent identity.

Today you produce that with the `scripts/mktoken` helper (development
tooling, not a production feature):

```bash
go run ./scripts/mktoken <AUTH_SECRET> <agentIdentityID> <tenantID> agent <credentialID>
```

Order of operations:

1. Create the agent credential (so it exists and is active):
   `POST /identities/{agentId}/credentials {"type":"agent_token","name":"mcp"}`.
2. Mint the JWT with mktoken using that credential's id as the `jti`
   argument and the agent identity id as `sub`.
3. Pass the JWT as `KANBANOS_TOKEN` (stdio) or bearer token (HTTP).

The API performs no online credential-secret verification for JWTs beyond
activity status -- signature plus active-credential check is the gate. A
first-class "agent token issuance endpoint" (login-as-agent or
token-exchange) is a **known gap**, tracked in
[docs/COVERAGE.md](../COVERAGE.md) section 29. Until it ships, mktoken (dev)
or an operator minting JWTs with the platform secret (prod) is the path.

## Revocation

- `GET /identities/{id}/credentials` lists credentials with status.
- `DELETE /credentials/{id}` sets status to revoked/ended; the next request
  carrying a token with that `jti` fails with `unauthorized`.
- Login picks the first **active** password credential for binding; rotating
  passwords therefore rotates the session binding.

## Workspace header

`X-Workspace-ID` is optional on REST requests; it is placed into the request
context and used by services that need an explicit workspace scope. It never
widens access -- authorization is still computed from identity +
memberships.
