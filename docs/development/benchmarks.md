# Benchmarks

Benchmarks are opt-in: they need a migrated PostgreSQL and are not part of CI.
Run them with the integration environment, as the tests do.

## Task list pagination: offset vs keyset (card #26)

`BenchmarkTaskPaginationDepth` in
[`tests/integration/task_pagination_bench_test.go`](../../tests/integration/task_pagination_bench_test.go)
creates a disposable tenant/workspace with **100,000 tasks** (numbers
1..100000), then times `TaskRepo.List` (offset) and `TaskRepo.ListCursor`
(keyset) for a 50-task page at depths 0, 1,000 and 99,000. Both paths include
the `count(*)` and the page query the API performs.

The benchmark asserts that the deep keyset page stays within 1.5x of the first
page and that the deep offset page grows past 1.5x: keyset seeks straight to
the cursor, offset has to read and discard every preceding row.

```bash
docker compose up -d postgres
DATABASE_URL=postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable \
  go run ./cmd/migrate -database "$DATABASE_URL" up
KANBANOS_INTEGRATION=1 \
DATABASE_URL=postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable \
  go test ./tests/integration -run '^$' -bench BenchmarkTaskPaginationDepth \
  -benchtime 50x -count 1
```

Recorded output (PostgreSQL 16, AMD EPYC, Go 1.27):

```
goos: linux
goarch: amd64
pkg: github.com/kanbanos/platform/tests/integration
cpu: AMD EPYC
BenchmarkTaskPaginationDepth/offset/depth-0-4         	      50	  18735998 ns/op	  136408 B/op	    1355 allocs/op
BenchmarkTaskPaginationDepth/keyset/depth-0-4         	      50	  19551483 ns/op	  137803 B/op	    1384 allocs/op
BenchmarkTaskPaginationDepth/offset/depth-1000-4      	      50	  21369008 ns/op	  136066 B/op	    1355 allocs/op
BenchmarkTaskPaginationDepth/keyset/depth-1000-4      	      50	  19691784 ns/op	  138132 B/op	    1391 allocs/op
BenchmarkTaskPaginationDepth/offset/depth-99000-4     	      50	  39143092 ns/op	  136109 B/op	    1355 allocs/op
BenchmarkTaskPaginationDepth/keyset/depth-99000-4     	      50	  19708437 ns/op	  137890 B/op	    1390 allocs/op
PASS
```

Reading it: the keyset page is flat (~19.5-19.7 ms from depth 0 to 99,000),
while the offset page roughly doubles (18.7 ms to 39.1 ms) because it reads
99,000 rows it then throws away. The ~19 ms floor in both is the shared
`count(*)` over the 100k-row fixture; the difference is the page scan. Timing
varies with the machine, which is why the assertions use 1.5x margins rather
than exact numbers.
