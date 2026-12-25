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
itself: `analytics` reads few pages and is slow.

## Budget check

```bash
make perf-budget DATABASE_URL='postgres://kanbanos:kanbanos@localhost:5544/kanbanos_perf?sslmode=disable'
```

Run it before a release. It fails when a path reads clearly more pages per
request (a quarter and 50 pages more) than
[`budget.json`](../../tests/performance/budget.json) records for the shape. It
judges pages, not times, so the result does not depend on the machine's load.
Paths without a recorded number are listed at the end and not checked: so far
`inbox_counts`, `inbox_groups`, `activity`, `board_activity`, `analytics`,
`transition`, `create`, `worker_events` and the whole `large` shape. After an
intended change, or to add these, record the new numbers with
`KANBANOS_PERF_BUDGET=update` in place of `check` and commit the file.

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
