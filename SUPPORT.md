# Support

KanbanOS is community-supported open-source software. This page explains
where to look first, where to ask, and what to expect.

## Start with the documentation

| If you want to... | Read |
|-------------------|------|
| Understand what KanbanOS is | [README.md](README.md) |
| Know what is actually implemented | [docs/COVERAGE.md](docs/COVERAGE.md) |
| Learn the architecture | [docs/architecture/overview.md](docs/architecture/overview.md) |
| Use the REST API | [docs/api/rest-api.md](docs/api/rest-api.md) and [authentication](docs/api/authentication.md) |
| Connect an MCP client | [docs/mcp/overview.md](docs/mcp/overview.md) and [setup](docs/mcp/setup.md) |
| Set up a development environment | [docs/development/setup.md](docs/development/setup.md) |
| Run the tests | [tests/README.md](tests/README.md) and [docs/development/testing.md](docs/development/testing.md) |
| Deploy it | [docs/deployment/docker.md](docs/deployment/docker.md) and [production](docs/deployment/production.md) |
| Operate it | [docs/operations/runbook.md](docs/operations/runbook.md) |
| Contribute | [CONTRIBUTING.md](CONTRIBUTING.md) and [AGENTS.md](AGENTS.md) |
| Look up a term | [docs/GLOSSARY.md](docs/GLOSSARY.md) |
| Get common questions answered | [docs/FAQ.md](docs/FAQ.md) |

## Where to ask

- **Bug**: open an issue with the bug report form
  (`.github/ISSUE_TEMPLATE/bug_report.yml`).
- **Feature idea**: open an issue with the feature request form
  (`.github/ISSUE_TEMPLATE/feature_request.yml`).
- **Question or open-ended discussion**: open a blank issue. Blank issues are
  enabled because there is no dedicated question template yet; put the
  question in the title.
- **Security vulnerability**: do **not** open an issue. Follow
  [SECURITY.md](SECURITY.md) and use GitHub Security Advisories.
- **Code of conduct concern**: see [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)
  for the reporting route.
- **Contribution help**: [CONTRIBUTING.md](CONTRIBUTING.md).

Before asking, search existing issues and check
[docs/COVERAGE.md](docs/COVERAGE.md) -- several limitations are known,
documented gaps rather than bugs.

When you report a problem, include:

- KanbanOS version, commit or image tag.
- How you run it (compose, local binaries, deployment).
- Exact commands and the full error message or log lines.
- What you expected and what happened.
- Redacted configuration; never paste `AUTH_SECRET`, JWTs, passwords or
  connection strings containing passwords.

## Support stance

- This is a community project. Support is best-effort, provided by
  maintainers and other users when they have time. There is no service-level
  agreement, guaranteed response time, or commercial support offering
  documented in this repository.
- Maintainers prioritize reproducible bug reports and pull requests. Feature
  requests are considered but are not commitments; see
  [docs/ROADMAP.md](docs/ROADMAP.md).
- If you operate KanbanOS for an organization, you own the deployment,
  upgrades, backups and incident response. The runbook and deployment docs are
  the intended starting point.
- Demo credentials shipped in the seed are not supported as production
  credentials and should never be exposed.

## Commercial support

There is no commercial support program published with this repository. If
that changes, it will be documented here and in [README.md](README.md) rather
than implied in issues.
