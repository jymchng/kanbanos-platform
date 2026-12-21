# Security Policy

KanbanOS is a multi-tenant work orchestration platform. Security reports are
taken seriously, and we prefer a private report over a public issue every
time.

## Supported versions

| Version | Supported |
|---------|-----------|
| 1.0.x   | Yes       |
| < 1.0   | No        |

Only the latest 1.x release receives security fixes. If you run a fork or an
old checkout, you are responsible for backporting fixes.

## Reporting a vulnerability

Use **GitHub Security Advisories** for private reporting:

1. Open the repository on GitHub.
2. Go to the **Security** tab.
3. Choose **Report a vulnerability** (private advisory).
4. Include the details below.

Do **not** open a public issue, pull request or discussion for a suspected
vulnerability. If you cannot use advisories, open a minimal issue that says
you need a private channel -- without technical details -- and a maintainer
will follow up.

Please include:

- The affected version, commit or image tag.
- Which component: REST API, WebSocket, MCP stdio, MCP HTTP, worker,
  migrations, web UI, or a configuration document.
- Reproduction steps or a proof of concept.
- Impact you observed (for example: cross-tenant read, privilege escalation,
  credential exposure).
- Relevant logs with secrets, tokens and personal data redacted.

We aim to acknowledge a report within five business days, confirm or reject
it after triage, and coordinate disclosure with you. We will credit you in
the advisory unless you ask us not to.

## What not to report publicly

Treat all of the following as private until a fix is released:

- Authentication or authorization bypass, including MCP tool authorization.
- Cross-tenant access or tenant-isolation failures.
- JWT forgery, signature confusion, or credential/revocation bypass.
- Exposure of `AUTH_SECRET`, password hashes, agent token secrets or any
  credential material.
- Injection (SQL, command, template), path traversal, SSRF, or unsafe file
  handling.
- Denial of service that is cheap to trigger and hard to mitigate.
- Any way to make configuration execute code. Guards, conditions and
  automation actions are declarative by design; a working escape is a
  vulnerability.
- Secrets committed to the repository or baked into an image.

General bugs, feature requests and questions belong in the issue tracker.

## Security model (what the code does)

This is a summary, not a guarantee. The authoritative details are in
[docs/api/authentication.md](docs/api/authentication.md),
[docs/api/authorization.md](docs/api/authorization.md),
[docs/mcp/authentication.md](docs/mcp/authentication.md) and
[docs/development/database.md](docs/development/database.md).

### Authentication and credentials

- All transports use **HS256 platform JWTs** signed with `AUTH_SECRET`. The API
  server refuses to start without it.
- Claims: `sub` (identity), `tid` (tenant), `typ` (human/agent/service),
  `jti` (credential id), `iat`, `exp` (24 hours), and a reserved `scope`.
- Every request checks that the credential referenced by `jti` is still
  active. Revoking a credential therefore takes effect on the next request,
  not when the JWT expires.
- Credentials (`password`, `api_key`, `agent_token`) are stored as
  **PBKDF2-SHA256** hashes (120000 iterations, per-credential salt, format
  `pbkdf2_sha256$<iters>$<salt>$<hash>`). Plaintext secrets are returned once
  at creation and never stored.
- Agent identities authenticate with a JWT whose `jti` points at an active
  agent credential. The raw `agent_token` secret is not accepted as a bearer
  token. There is no agent login or token-exchange endpoint yet; development
  uses `scripts/mktoken`, and production requires an operator to mint the JWT
  with the platform secret. This gap is tracked in
  [docs/COVERAGE.md](docs/COVERAGE.md).

### Tenancy and authorization

- Every record carries `tenant_id`; repositories always filter on the tenant
  from the token's `tid` claim, never from request data.
- The optional `X-Workspace-ID` header narrows context; it never widens
  access.
- Authorization is evaluated in application services by the policy engine:
  RBAC roles, ABAC rules and membership scopes (tenant, workspace, hierarchy
  node subtree, board), producing explainable decisions with a reason and
  matched rules. Deny rules win.
- Identity always comes from the authenticated token, never from tool or
  handler arguments.

### MCP

- Streamable HTTP authenticates every request with a bearer JWT; stdio
  authenticates once at process start and exits if the token or credential is
  invalid.
- Tool calls and resource reads in the API server process are recorded in
  `mcp_tool_invocations` and `mcp_resource_access`; stdio mode composes
  without that recorder.
- MCP tool calls pass through a per-identity/session token-bucket limiter
  (`MCP_RATE_LIMIT_*`) that returns structured `rate_limited` errors with a
  retry hint. Audit records remain the longer-term abuse-detection mechanism.

### Known limitations operators must account for

- PostgreSQL row-level security is **not** enabled. Tenant isolation is
  application-level scoping plus audit trails. The schema is compatible with
  adding RLS later.
- Attachments are metadata records only; no file storage driver is wired.
- Webhook delivery is not implemented.
- Metrics and tracing endpoints are reserved but not implemented.
- The demo seed contains well-known passwords and agent token prefixes. It is
  for development only.

## Operator hardening

If you deploy KanbanOS:

- Generate a long random `AUTH_SECRET` (32+ bytes) and inject it from a secret
  manager. Anyone holding it can mint valid JWTs for any identity.
- Rotate `AUTH_SECRET` deliberately: rotation invalidates every outstanding
  token at once. Update all processes together.
- Terminate TLS at a reverse proxy. Do not expose `/mcp` publicly unless agents
  need it; bearer auth is the only gate there.
- Change the default PostgreSQL credentials from `docker-compose.yml` for any
  shared environment, and use least-privilege database roles (a separate role
  for migrations).
- Never apply the demo seed to production, and remove or rotate any demo
  credentials that reach a shared environment.
- Revoke credentials you no longer use (`DELETE /api/v1/credentials/{id}`);
  the check is immediate.
- Monitor `audit_events`, `mcp_tool_invocations`, `mcp_resource_access` and
  outbox lag. There is no metrics endpoint to do it for you.
- Keep Go, PostgreSQL, npm dependencies and the base images updated.
- Back up PostgreSQL and test restores:
  [docs/deployment/backup-and-recovery.md](docs/deployment/backup-and-recovery.md).

Deployment guidance:
[docs/deployment/production.md](docs/deployment/production.md) and
[docs/deployment/configuration.md](docs/deployment/configuration.md).

## Disclosure policy

We follow coordinated disclosure: the report stays private in the advisory
until a fix or mitigation is available, then the advisory is published with
credit. Please give us a reasonable window before publishing details
yourself.
