# Board read benchmarks

`tests/integration/board_read_bench_test.go` seeds one large board and measures
each board read path with the pgx statement tracer, so a timing change and a
query-count change are reported together.

## Fixture

- 500 cards on one fixture board, with workflow instances and assignees.
- 50 comments on the first card.
- 250 `blocks` relationships between cards.
- 500 domain events, enough to exercise the board activity feed.

The fixture uses `fixtureBoard`, so it is created and removed per run in an
integration database. Never point it at the deployed database: use a throwaway
Postgres database, as with the rest of `tests/integration`.

## Commands

```bash
# query-count guard (fails on a regression)
KANBANOS_INTEGRATION=1 DATABASE_URL='postgres://.../throwaway' \
  go test ./tests/integration -run TestBoardReadPathQueryBudget -count=1 -v

# timings + queries/op
KANBANOS_INTEGRATION=1 DATABASE_URL='postgres://.../throwaway' \
  go test ./tests/integration -run '^$' -bench BenchmarkBoardReadPaths -benchtime=5x
```

## Baseline

Recorded on a local Postgres 16 container, 5 iterations per path. Timings are
machine-dependent; the query counts are the regression contract.

| Read path | Queries | Time (ns/op) |
|---|---:|---:|
| snapshot | 5-6 | 6,860,299 |
| list | 2 | 4,454,027 |
| cursor | 2 | 2,754,583 |
| activity | 2 | 20,410,723 |
| dependencies | 1 | 4,210,087 |
| comments | 1 | 1,129,368 |
| identities | 2 | 1,696,539 |

The first snapshot call issues 6 statements; warm calls issue 5. The guard
baseline records 6, so an extra statement on either path fails. One of them,
added by card #208, counts the board's pending cards for
`hidden_pending_triage`, using `tasks_board_triage_idx`. A board with more
cards than the snapshot limit adds one count per workflow state. The snapshot
timing above predates cards #208 and #250: it read 200 of the 500 cards, and
the snapshot now reads all of them.

`TestBoardReadPathQueryBudget` asserts these exact ceilings:

```text
snapshot 6 · list 2 · cursor 2 · activity 2 · dependencies 1 · comments 1 · identities 2
```

A deliberate change to a read path should update both the test ceiling and
this table in the same PR.
