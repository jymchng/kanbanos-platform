# API performance harness

`BenchmarkHotPaths` in
[`tests/performance`](../../tests/performance/hot_paths_test.go) measures the
hot API paths over HTTP: it creates and seeds a database, starts the real
`cmd/server` binary on it, and reports throughput and latency percentiles per
path. It measures only, unless you ask for the [budget check](#budget-check);
CI does not run it.

## Run it

```bash
KANBANOS_INTEGRATION=1 \
DATABASE_URL='postgres://kanbanos:kanbanos@localhost:5544/kanbanos_perf?sslmode=disable' \
  go test ./tests/performance -run '^$' -bench HotPaths -benchtime 5s -cpu 4
```

`DATABASE_URL` names a database that **does not exist yet**. The harness
creates it, applies `migrations/`, seeds it and drops it at the end, so the
role needs `CREATEDB` and access to the `postgres` maintenance database. Two
checks protect other data:

- the integration suite's guard (`tests/testdb`) refuses a database named
  `kanbanos`, the deployed one;
- a database that already exists is refused, never reused or dropped. After an
  interrupted run (Ctrl-C), drop the leftover database by hand.

Use a separate PostgreSQL server as well: load on the deployed server slows it
down whatever the database is called.

| Setting | Default | Meaning |
|---|---|---|
| `KANBANOS_PERF_SHAPE` | `default` | `default`: 10,000 cards, 1,000 on each of 10 boards. `large`: 200,000 cards on 200 boards, 50,000 of them on the measured board. Each card has 5 events |
| `KANBANOS_PERF_CARDS` | per shape | cards to seed (at least 2000), spread as the shape says |
| `KANBANOS_PERF_BUDGET` | none | `check` or `update` the [budget](#budget-check) |
| `KANBANOS_PERF_KEEP` | none | `1` keeps the database, to run `EXPLAIN` by hand; drop it yourself |
| `-cpu` | all cores | concurrent clients; each sends its next request when the last one is answered |
| `-benchtime` | `1s` | time per path, or `500x` for a fixed number of requests |
| `-count` | `1` | repetitions of each path, all on the one seeded database |

The `large` shape needs about 1.1 GB of disk for the database, plus the server's
write-ahead log (seen at a tenth of its size: 115 MB). Pick paths with, for
example, `-bench 'HotPaths/^list_'`; seeding is the same for one path or all.

A run takes a few minutes, more on a busy machine. Without `KANBANOS_INTEGRATION=1` the
benchmark skips, and without `-bench` it is not started at all, so
`go test ./...` needs no database.

## What is measured

| Name | Request |
|---|---|
| `board_snapshot` | `GET /boards/{id}/snapshot?include_cancelled=true`, what the web board loads, without `If-None-Match` |
| `board_snapshot_filtered`, `_text` | the same with type, priority and tag filters, or with a text |
| `board_list`, `filtered_list` | `GET /tasks?board_id=…&limit=50`, plain and with `state`, `priority` and `tag` filters |
| `list`, `list_*` | `GET /tasks?workspace_id=…&limit=100`, what the web task list loads: plain, a page halfway by cursor, and with each sort or filter alone |
| `task_search` | `GET /search`, rotating through a term matching 1 card in 11, one matching 1 in 77 and one matching a single title |
| `task_detail`, `task_timeline`, `task_duplicates` | what opening a card loads |
| `inbox`, `inbox_counts`, `inbox_groups` | the notifications of one person, who has one for every tenth card |
| `activity`, `board_activity` | the audit log and a board's activity feed |
| `analytics` | `GET /analytics`, each time for another range, because the report is cached for 30 seconds |
| `transition` | `POST /tasks/{id}/transitions`, moving cards between `implementation` and `blocked` |
| `create` | `POST /tasks` |
| `worker_events` | `cmd/worker` handling events that wait in the outbox, in events per second |

Every seeded value, ids and timestamps included, is computed from the card
number, so a given shape and size always produce the same rows; `dataset-md5` in
the output is a checksum over the card content, and results are comparable
only when it matches.

Latency is measured in the client, from sending the request to reading the
last body byte, and includes authentication, authorization and gzip. The
client, the server and usually PostgreSQL share the machine, so throughput is
a figure for that machine, not the server's capacity.

`buffers/op` is how many 8 kB pages PostgreSQL read for one request, from memory
or disk. It hardly depends on what else the machine does, so on a busy machine
compare it before you compare times. It does not show time spent in the server
itself.

## Budget check

```bash
make perf-budget DATABASE_URL='postgres://kanbanos:kanbanos@localhost:5544/kanbanos_perf?sslmode=disable'
```

Run it before a release. It fails when a path reads clearly more pages per
request (a quarter and 50 pages more) than
[`budget.json`](../../tests/performance/budget.json) records for the shape. It
judges pages, not times, so the result does not depend on the machine's load.
Paths without a recorded number are listed at the end and not checked; so far
every path of both shapes has one. After an intended change record the new
numbers with `KANBANOS_PERF_BUDGET=update` in place of `check` and commit the
file. The default shape takes about 3 minutes, `large` about 20.

Both modes start the server with a single database connection: each connection
publishes its page counts on its own schedule, and with several of them pages of
one path were counted for a later one. Without `KANBANOS_PERF_BUDGET` the server
runs with its normal pool, so take times from such a run and pages from the budget
modes. Autovacuum is off in the benchmark's database, because its reads count too.

A few paths still get another plan from run to run (`filtered_list` 966 or 1,349
pages, `activity` 237 or 535). The default budget is the highest of several runs. When an update lowers a
path that you did not change, keep the old number.

## Large shape

Recorded 2026-12-28 with one client on the machine described below, load average
20-30. "Before" is commit `8bb54f46`, "after" is card #398 with the `main` of that
day; both have `dataset-md5` `9e2d11e835b8a6ae345b0ca3701ab585`. The pages come
from the budget mode, the times from separate runs with 20 and 10 requests a
path. Compare the pages: times of two runs on a shared machine differ by up to a
factor of two without any change.

| Path | Pages before | after | p50 ms before | after | p95 ms before | after |
|---|---:|---:|---:|---:|---:|---:|
| `board_snapshot` | 242,882 | 28,314 | 1,399 | 699 | 1,704 | 1,421 |
| `board_snapshot_filtered` | 56,198 | 47,303 | 891 | 1,103 | 1,197 | 1,685 |
| `board_snapshot_text` | 45,057 | 45,089 | 914 | 1,696 | 1,317 | 2,384 |
| `board_list` | 451 | 362 | 83 | 94 | 100 | 197 |
| `filtered_list` | 27,510 | 15,785 | 293 | 289 | 408 | 581 |
| `list` | 15,129 | 16,385 | 507 | 493 | 904 | 695 |
| `list_deep_page` | 16,184 | 16,304 | 396 | 493 | 493 | 692 |
| `list_sort_created` | 31,169 | 30,812 | 1,198 | 1,886 | 1,702 | 2,204 |
| `list_sort_priority` | 30,877 | 30,850 | 1,515 | 1,281 | 1,980 | 1,895 |
| `list_sort_votes` | 430,903 | 30,981 | 4,292 | 1,485 | 6,185 | 2,014 |
| `list_state` | 5,710 | 5,710 | 189 | 195 | 280 | 396 |
| `list_type` | 16,253 | 16,334 | 492 | 409 | 785 | 603 |
| `list_priority` | 16,948 | 16,942 | 592 | 410 | 718 | 607 |
| `list_assignee` | 10,514 | 10,491 | 295 | 394 | 401 | 690 |
| `list_unassigned` | 16,336 | 16,427 | 485 | 482 | 696 | 691 |
| `list_tag` | 15,280 | 15,281 | 307 | 310 | 602 | 405 |
| `list_text` | 3,458 | 3,450 | 294 | 214 | 497 | 501 |
| `list_blocked` | 1,313,406 | 93,522 | 5,182 | 3,410 | 7,180 | 3,984 |
| `list_resolution` | 6,844 | 6,844 | 188 | 115 | 289 | 378 |
| `list_not_cancelled` | 15,406 | 16,505 | 510 | 383 | 697 | 496 |
| `list_due_before` | 21,620 | 22,008 | 194 | 293 | 285 | 400 |
| `list_voted` | 21,488 | 22,584 | 480 | 511 | 606 | 703 |
| `list_min_votes` | 420,337 | 70,542 | 1,287 | 402 | 1,413 | 595 |
| `list_node` | 6,259 | 6,159 | 99 | 187 | 200 | 288 |
| `list_component` | 92,196 | 85,154 | 396 | 604 | 509 | 1,025 |
| `list_triage` | 41 | 23 | 1.0 | 1.8 | 81 | 6.0 |
| `task_search` | 2,741 | 2,738 | 103 | 115 | 193 | 396 |
| `task_detail` | 35 | 36 | 5.2 | 2.1 | 94 | 74 |
| `task_timeline` | 57 | 59 | 7.1 | 13 | 91 | 96 |
| `task_duplicates` | 17 | 21 | 0.4 | 1.5 | 1.5 | 108 |
| `inbox` | 580 | 676 | 6.8 | 20 | 105 | 380 |
| `inbox_counts` | 574 | 574 | 6.4 | 26 | 83 | 202 |
| `inbox_groups` | 576 | 577 | 494 | 814 | 706 | 1,215 |
| `activity` | 5,089 | 5,268 | 190 | 175 | 275 | 278 |
| `board_activity` | 482,979 | 15,728 | 1,194 | 611 | 1,887 | 1,599 |
| `analytics` | 48,871 | 48,871 | 8,299 | 13,577 | 12,674 | 17,519 |
| `transition` | 136 | 139 | 93 | 16 | 203 | 186 |
| `create` | 110 | 108 | 86 | 105 | 295 | 499 |
| `worker_events` | 62 | 66 | - | - | - | - |

What remains high reads every card it counts: an exact total over a workspace of
200,000 cards costs about 15,000 pages, in every `list*` row.

### Analytics after card #486

`analytics` replayed every event of the tenant on each request. Median of 7 runs
on this shape, load average 15-19: query 5.0 s, transfer 0.9 s, decoding 0.8 s,
calculation 1.3 s, JSON 0.3 s. A replay in SQL alone took 5.9 s, because it still
sorts every event by card, so the replayed steps are now stored (see
[database](database.md)). Alternating requests to both servers on one database,
load average 30:

| | Pages | p50 ms | p95 ms | Server memory |
|---|---:|---:|---:|---:|
| before | 49,203 | 15,404 | 18,292 | 255 MB |
| after | 5,432 | 1,003 | 1,217 | 21 MB |

In the default shape it reads 235 pages instead of 2,471. The price is paid by
changes: an event that the report needs takes 1-2 ms longer to write, and
`transition` reads 177 pages instead of 117 (large: 224 instead of 139).

## Baseline

Recorded 2026-12-25 on a **noisy, shared machine**: a cloud VM with 4 AMD EPYC
cores and 8 GB of memory running other builds and tests at the same time (load
average 5-11), PostgreSQL 16.16 in a container limited to 512 MB, Go 1.27.5.
These are two consecutive runs of the command above on the same code.

**The `board_snapshot` rows predate card #250.** The snapshot then returned only
200 of the board's 1,000 cards; it now returns all of them, so expect slower
numbers. In alternating runs on the same busy machine (load average 17-20) its
p50 was 60-102 ms before that change and 118-216 ms after it.

```
cards: 10000
boards: 10
board-cards: 1000
dataset-md5: 9c4673f33fdaec94889cdb09b31b7bff
database-size: 30 MB
postgres: 16.16
goos: linux
goarch: amd64
pkg: github.com/kanbanos/platform/tests/performance
cpu: AMD EPYC
BenchmarkHotPaths/board_snapshot-4         	     630	        37.27 p50-ms	        68.70 p95-ms	        85.57 p99-ms	        99.86 req/s
BenchmarkHotPaths/board_list-4             	    1758	        12.98 p50-ms	        30.11 p95-ms	        43.53 p99-ms	       266.7 req/s
BenchmarkHotPaths/filtered_list-4          	    1010	        19.87 p50-ms	        50.57 p95-ms	        67.50 p99-ms	       174.3 req/s
BenchmarkHotPaths/task_search-4            	     187	       125.9 p50-ms	       237.1 p95-ms	       298.7 p99-ms	        29.27 req/s
BenchmarkHotPaths/transition-4             	    1368	        15.91 p50-ms	        39.31 p95-ms	        60.13 p99-ms	       218.7 req/s
```

```
BenchmarkHotPaths/board_snapshot-4         	     406	        72.41 p50-ms	       125.3 p95-ms	       163.5 p99-ms	        52.67 req/s
BenchmarkHotPaths/board_list-4             	    1047	        18.10 p50-ms	        40.84 p95-ms	        57.54 p99-ms	       196.6 req/s
BenchmarkHotPaths/filtered_list-4          	    1208	        16.72 p50-ms	        38.42 p95-ms	        50.27 p99-ms	       213.2 req/s
BenchmarkHotPaths/task_search-4            	     364	        67.01 p50-ms	       120.8 p95-ms	       149.7 p99-ms	        55.58 req/s
BenchmarkHotPaths/transition-4             	    2154	        12.98 p50-ms	        40.07 p95-ms	        57.26 p99-ms	       248.5 req/s
```

The same code differed by up to a factor of two between the runs, so treat
these numbers as orders of magnitude. To judge a change, do not compare with
this table: run the old and the new code on the same quiet machine, several
times each (`-count 6`), and compare the two outputs with
[`benchstat`](https://pkg.go.dev/golang.org/x/perf/cmd/benchstat), which reads
this format.
