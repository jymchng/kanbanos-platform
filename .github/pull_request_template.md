## Summary

<!-- What changed, and why? Keep it focused on one logical change. -->

## Screenshots

<!-- REQUIRED for any UI change. Drag images into this section (GitHub hosts them),
     or attach them to the KanbanOS task and paste the markdown links.
     Bug fixes: include before AND after. Backend-only changes: write "No UI change". -->

| Before | After |
|--------|-------|
|        |       |

## Related issue

<!-- Closes #123 -->

## Type of change

- [ ] Bug fix
- [ ] New feature
- [ ] Refactor (no behavior change)
- [ ] Documentation
- [ ] Migration / schema change
- [ ] Frontend
- [ ] Build / CI / tooling

## How was it tested?

<!-- Paste the commands you ran and their outcome. -->

```bash
gofmt -l .
go vet ./...
go test ./...
```

For concurrency-sensitive changes also run `go test -race ./...`.
For the opt-in MCP stdio test: `KANBANOS_INTEGRATION=1 go test ./tests/integration/... -v`
(needs a migrated, seeded PostgreSQL).

## Checklist

- [ ] `gofmt -l .` prints nothing and `go vet ./...` passes.
- [ ] Tests cover the change (or the PR explains why no test is possible).
- [ ] UI changes include screenshots in the PR's Screenshots section
      (before/after for bug fixes); see "Screenshots for UI changes" in
      [CONTRIBUTING.md](CONTRIBUTING.md).
- [ ] Schema changes add a new `migrations/000NNN_*.up.sql` + `.down.sql`;
      `000001`/`000002` are untouched.
- [ ] New repository queries are tenant-scoped.
- [ ] Authorization goes through the policy service, not ad-hoc handler checks.
- [ ] No business logic was copied into an HTTP handler or MCP tool.
- [ ] Errors use `internal/shared/errors`; no new error shapes.
- [ ] Events are published through the outbox in the same transaction as the
      state change.
- [ ] No product semantics are hardcoded (state keys, node types, task types)
      outside seed/fixture data.
- [ ] Documentation is updated when behavior changes: `docs/COVERAGE.md`,
      `docs/api/rest-api.md`, `docs/mcp/tools.md`, `CHANGELOG.md`.
- [ ] No secrets, `.env` files, binaries or `node_modules` are included.

## Notes for reviewers

<!-- Trade-offs, follow-ups, or areas that deserve extra scrutiny. -->
