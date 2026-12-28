# Continuous Integration

The CI workflow lives in [`.github/workflows/ci.yml`](../.github/workflows/ci.yml).
It is the test harness for this repository: changes to it are validated by
running it on a pull request, not by running the checks locally.

## Triggers

| Event | When it runs |
|-------|--------------|
| `push` to `main` | Every merge, including merges of fork PRs (CodeQL re-analyzes there). |
| `pull_request` | Opened, synchronized (new push), reopened. |
| `workflow_dispatch` | Manually from the Actions tab or `gh workflow run CI`. |

## Global settings

- **`permissions: contents: read`** -- the workflow token is read-only by
  default. Only the CodeQL job elevates (`security-events: write`, `actions:
  read`, `packages: read`). No job uses repository secrets, so fork PRs run
  with exactly the same capabilities as branch PRs.
- **`concurrency`** -- one run per ref; a new push cancels the in-flight run
  (`cancel-in-progress: true`).
- Every job sets `timeout-minutes` so a hung service or test cannot burn the
  default six hours.

## Jobs

| Job id | Display name | Blocks merge? | What it does |
|--------|--------------|---------------|--------------|
| `go` | `Build, vet and test` | **Yes (required)** | gofmt check, `go vet`, `go build`, unit tests with coverage, Postgres 16 service, migrations, MCP stdio integration tests. Uploads logs/coverage on failure. |
| `race` | `Race detector (subset)` | No | `go test -race ./internal/...` (concurrency-sensitive, DB-free packages). |
| `web` | `Web build` | **Yes (required)** | Node 22, npm cache, `npm ci`, `npm run typecheck`, `npm run lint` (errors fail, warnings do not), `npm run build` with the bundle budget, `npm test`; uploads `web/dist`. |
| `docker` | `Docker image` | No | `docker build` of the repository Dockerfile (no push) to prove the image still builds. |
| `lint` | `golangci-lint` | No | golangci-lint v2 against a migrated copy of the v1 config; advisory until the baseline is clean. |
| `govulncheck` | `govulncheck` | No | Known-vulnerability scan of the Go module graph and reachable code. |
| `dependency-review` | `Dependency review` | No | PR-only. Fails on newly introduced vulnerable or disallowed dependencies. |
| `codeql` | `CodeQL (go)` / `CodeQL (javascript-typescript)` | No | Code scanning; matrix with `fail-fast: false`. Skipped for fork PRs (read-only token cannot upload results). |
| `gosec` | `gosec (advisory)` | No | Security static analysis; SARIF report uploaded as an artifact, never fails the run. |

### Required checks

Branch protection on `main` requires exactly:

- **`Build, vet and test`**
- **`Web build`**

These are the *display names* of the `go` and `web` jobs. Renaming those jobs
(or changing their `name:`) silently un-gates `main`, so treat the names as
API. Adding jobs is safe; renaming or deleting these two is not.

## Artifacts

| Artifact | Produced by | When |
|----------|-------------|------|
| `go-diagnostics` (`unit-tests.log`, `integration.log`, `coverage.out`) | `go` | Only on failure |
| `web-dist` | `web` | On success |
| `gosec-sarif` | `gosec` | Always |

Download with `gh run download <run-id> -R jymchng/kanbanos-platform`.

## Reproducing each job locally

You need Go (per `go.mod`), Node 22 and Docker.

```bash
# go -- format, vet, build, unit tests
gofmt -l .
go vet ./...
go build ./...
go test ./... -covermode=atomic -coverprofile=coverage.out

# go -- Postgres, migrations and the MCP stdio integration test
docker compose up -d postgres          # postgres:16 on localhost:5432, kanbanos/kanbanos
export DATABASE_URL='postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable'
go run ./cmd/migrate -database "$DATABASE_URL" up
KANBANOS_INTEGRATION=1 go test ./tests/integration/... -v
docker compose down -v                # clean up

# race
go test -race ./internal/...

# web
cd web && npm ci --no-audit --no-fund && npm run typecheck && npm run build

# docker
docker build --tag kanbanos:ci .

# lint (advisory)
golangci-lint migrate && golangci-lint run

# govulncheck (CI scans with the latest stable Go, not the go.mod minimum)
go install golang.org/x/vuln/cmd/govulncheck@v1.11.0
"$(go env GOPATH)/bin/govulncheck" ./...

# gosec (advisory)
go install github.com/securego/gosec/v2/cmd/gosec@v2.31.0
"$(go env GOPATH)/bin/gosec" -no-fail -fmt=sarif -out=gosec.sarif ./...
```

`dependency-review` and `codeql` only run inside GitHub Actions: dependency
review needs the PR base/head comparison, and CodeQL's database and query packs
are built by the action. For a local pre-check of dependency changes use
`git diff origin/main -- go.mod go.sum web/package-lock.json`.

Note on remotes: the integration test prepends a pinned toolchain directory to
`PATH`. On a machine without that directory the entry is simply ignored and the
ambient `go` is used, so the same command works locally and on runners.

Note on Go versions: the build and test jobs use the version in `go.mod`
(currently `1.25.0`), while `govulncheck` deliberately uses the latest stable
Go. Standard-library advisories are fixed by upgrading the toolchain, so
scanning with a pinned, possibly end-of-life patch version would report
vulnerabilities this repository cannot fix. Dependency findings are unaffected
by the toolchain choice.

## Adding a job safely

1. **Verify every action tag exists before using it.** A missing tag fails the
   job at startup with "unable to resolve action".
   ```bash
   gh api repos/<owner>/<repo>/releases/latest -q .tag_name
   gh api repos/<owner>/<repo>/tags --paginate -q '.[].name' | sort -V
   ```
   Prefer a moving major tag only when it is listed; otherwise pin the exact
   release (e.g. `golangci/golangci-lint-action@v10.0.0`, because upstream has
   no `v10` major tag).
2. Give the job a `name:`, `runs-on:`, and `timeout-minutes:`.
3. Keep the default `contents: read` permission; add job-level permissions only
   for what the job truly needs.
4. Use a matrix only when the variants are independent, and set
   `strategy.fail-fast: false`.
5. Do not depend on repository secrets -- fork PRs do not receive them.
6. Never rename `Build, vet and test` or `Web build`.
7. Add the job to the table above and to the local reproduction section.
8. Push the branch and watch it: `gh pr checks <PR#> --watch`.

## When a run is red

```bash
gh run list -R jymchng/kanbanos-platform --branch feat/kos-ci-hardening
gh run view <run-id> -R jymchng/kanbanos-platform --log-failed
```

Fix the cause, push, and let concurrency cancel the stale run. If a security
job is noisy rather than wrong, make it advisory (`continue-on-error: true`)
with a comment explaining why -- do not delete the gate silently.

## Dependency updates

[`.github/dependabot.yml`](../.github/dependabot.yml) opens weekly grouped PRs
for `gomod`, `npm` (`/web`), `github-actions` and `docker`. Dependabot PRs run
the same workflow, so a broken bump is caught by the required checks.
