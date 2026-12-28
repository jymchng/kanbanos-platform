// Package performance measures the hot API paths of the real server binary
// against a seeded PostgreSQL. See docs/development/api-performance.md.
package performance

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	appboard "github.com/kanbanos/platform/internal/application/board"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/pagination"
	"github.com/kanbanos/platform/tests/testdb"
)

const (
	defaultCards = 10000
	authSecret   = "perf-harness-secret"
)

// BenchmarkHotPaths creates the database named by DATABASE_URL, migrates and
// seeds it, starts cmd/server on it and times each hot path over HTTP. The
// database must not exist beforehand and is dropped at the end.
//
// Concurrency is the usual -cpu value: one closed-loop client per GOMAXPROCS.
func BenchmarkHotPaths(b *testing.B) {
	if os.Getenv("KANBANOS_INTEGRATION") != "1" {
		b.Skip("set KANBANOS_INTEGRATION=1 and DATABASE_URL (a database to create) to run this benchmark")
	}
	sh, cards := datasetShape(b)
	budget := loadBudget(b, sh.name)
	dsn := testdb.URL(b)
	ctx := context.Background()

	bin := buildBinaries(b)
	createDatabase(ctx, b, dsn)
	migrate := exec.Command(filepath.Join(bin, "migrate"), "-database", dsn, "-migrations", filepath.Join("..", "..", "migrations"), "up")
	if out, err := migrate.CombinedOutput(); err != nil {
		b.Fatalf("migrate: %v\n%s", err, out)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		b.Fatalf("connect: %v", err)
	}
	b.Cleanup(func() { _ = conn.Close(ctx) })
	data := seedDataset(ctx, b, conn, sh, cards)
	var pgVersion string
	if err := conn.QueryRow(ctx, `SHOW server_version`).Scan(&pgVersion); err != nil {
		b.Fatal(err)
	}
	var env []string
	if budget.mode != "" { // see buffersPerRequest
		env = append(env, "DB_MAX_CONNS=1")
	}
	api := startServer(b, filepath.Join(bin, "server"), dsn, env...)
	api.db = conn

	// Go benchmark format configuration lines, which benchstat understands.
	fmt.Printf("shape: %s\ncards: %d\nboards: %d\nboard-cards: %d\nevents: %d\ndataset-md5: %s\ndatabase-size: %s\npostgres: %s\n",
		sh.name, cards, sh.boards, cards/sh.step, cards*eventsPerCard, data.fingerprint, data.size, pgVersion)

	board := url.QueryEscape(data.boardID)
	// Terms of different selectivity: 1 in 11 cards, 1 in 77, and one card.
	searches := []string{"billing", "Fix login", "case " + strconv.Itoa(cards/2)}
	card := func(i int) string { return data.cards[i%len(data.cards)] }
	always := func(r request) func(int) request { return func(int) request { return r } }
	snapshot := func(query string) func(int) request { // what the web board loads
		return always(get("/boards/" + board + "/snapshot?include_cancelled=true" + query))
	}
	onBoard := func(query string) func(int) request {
		return always(get("/tasks?limit=50&board_id=" + board + query))
	}
	inWorkspace := func(query string) func(int) request { // what the web task list loads
		return always(get("/tasks?limit=100&workspace_id=" + seedWorkspaceID + query))
	}

	// Each card alternates between two states, so the run never uses the cards
	// up; the position is kept across the increasing b.N rounds.
	var moves, created, reports atomic.Int64
	transition := func(int) request {
		move := int(moves.Add(1) - 1)
		key := "block"
		if move/len(data.movable)%2 == 1 {
			key = "unblock"
		}
		return request{
			method: http.MethodPost,
			path:   "/tasks/" + data.movable[move%len(data.movable)] + "/transitions",
			body:   `{"transition_key":"` + key + `"}`,
		}
	}
	create := func(int) request {
		return request{
			method: http.MethodPost, path: "/tasks", status: http.StatusCreated,
			body: fmt.Sprintf(`{"workspace_id":%q,"board_id":%q,"type_key":"task","priority":"medium","title":"New card %d","description":"Created by the harness","attributes":{"acceptance_criteria":"exists"}}`,
				seedWorkspaceID, data.boardID, created.Add(1)),
		}
	}
	// The report is cached for a while per range, so every request asks for
	// another start.
	analytics := func(int) request {
		from := time.Now().AddDate(0, 0, -30-int(reports.Add(1)%330))
		return get("/analytics?from=" + from.Format(time.DateOnly))
	}

	// marker and want check the content once: an empty answer would still be a
	// fast 200.
	const task = `"state_key":`
	paths := []struct {
		name   string
		marker string
		want   int
		next   func(i int) request
	}{
		{"board_snapshot", task, min(cards/sh.step, appboard.DefaultSnapshotLimit), snapshot("")},
		{"board_snapshot_filtered", task, 1, snapshot("&priority=high&tag=backend&type=task")},
		{"board_snapshot_text", task, 1, snapshot("&q=billing")},
		{"board_list", task, 50, onBoard("")},
		{"filtered_list", task, 1, onBoard("&state=backlog&priority=high&tag=backend")},
		{"list", task, 100, inWorkspace("")},
		{"list_deep_page", task, 100, inWorkspace("&cursor=" + pagination.NumberCursor{
			Number: int64(cards / 2), ID: data.cards[0], Sort: "number", Order: "desc"}.Encode())},
		{"list_sort_created", task, 100, inWorkspace("&sort=created_at")},
		{"list_sort_priority", task, 100, inWorkspace("&sort=priority")},
		{"list_sort_votes", task, 100, inWorkspace("&sort=votes")},
		{"list_state", task, 100, inWorkspace("&state=review")},
		{"list_type", task, 100, inWorkspace("&type=bug")},
		{"list_priority", task, 100, inWorkspace("&priority=critical")},
		{"list_assignee", task, 100, inWorkspace("&assignee=" + seedHumanID)},
		{"list_unassigned", task, 100, inWorkspace("&unassigned=true")},
		{"list_tag", task, 100, inWorkspace("&tag=backend")},
		{"list_text", task, 1, func(i int) request {
			return inWorkspace("&q=" + url.QueryEscape(searches[i%len(searches)]))(i)
		}},
		{"list_blocked", task, 100, inWorkspace("&blocked=true")},
		{"list_resolution", task, 100, inWorkspace("&resolution=completed")},
		{"list_not_cancelled", task, 100, inWorkspace("&cancelled=false")},
		{"list_due_before", task, 100, inWorkspace("&due_before=2026-03-01T00:00:00Z")},
		{"list_voted", task, 50, inWorkspace("&voted_by=" + seedHumanID)},
		{"list_min_votes", task, 50, inWorkspace("&min_votes=1")},
		{"list_node", task, 100, inWorkspace("&node_id=" + seedNodeID)},
		{"list_component", task, 100, inWorkspace("&component_id=" + seedComponentID)},
		{"list_triage", `"items"`, 0, inWorkspace("&triage_state=pending")},
		{"task_search", `"type":"task"`, 1, func(i int) request {
			return get("/search?workspace_id=" + seedWorkspaceID + "&q=" + url.QueryEscape(searches[i%len(searches)]))
		}},
		{"task_detail", task, 1, func(i int) request { return get("/tasks/" + card(i)) }},
		{"task_timeline", `"kind":`, 1, func(i int) request { return get("/tasks/" + card(i) + "/timeline") }},
		{"task_duplicates", `"items"`, 0, func(i int) request { return get("/tasks?limit=5&duplicate_of=" + card(i)) }},
		{"inbox", `"resource_id":`, 50, always(get("/inbox?limit=50"))},
		{"inbox_counts", `"unread":`, 1, always(get("/inbox/counts"))},
		{"inbox_groups", `"resource_id":`, 1, always(get("/inbox/groups"))},
		{"activity", `"resource_id":`, 50, always(get("/activity?limit=50"))},
		{"board_activity", `"kind":`, 50, always(get("/boards/" + board + "/activity?limit=50"))},
		{"analytics", `"counts":`, 30, analytics},
		// The writes come last.
		{"transition", task, 1, transition},
		{"create", task, 1, create},
	}
	for _, p := range paths {
		var buffers float64
		b.Run(p.name, func(b *testing.B) {
			if buffers == 0 { // the first round only
				api.expect(b, p.next(0), p.marker, p.want)
				buffers = api.buffersPerRequest(b, p.next)
				budget.record(p.name, buffers)
			}
			api.measure(b, p.next)
			b.ReportMetric(buffers, "buffers/op")
		})
	}
	worker := filepath.Join(bin, "worker")
	var buffers float64
	b.Run("worker_events", func(b *testing.B) {
		if buffers == 0 {
			_, buffers = drainOutbox(b, conn, worker, dsn, 200)
			budget.record("worker_events", buffers)
		}
		rate, _ := drainOutbox(b, conn, worker, dsn, max(b.N, 200))
		b.ReportMetric(0, "ns/op")
		b.ReportMetric(rate, "events/s")
		b.ReportMetric(buffers, "buffers/op")
	})
	budget.finish(b)
}

// datasetShape reads KANBANOS_PERF_SHAPE and KANBANOS_PERF_CARDS.
func datasetShape(b *testing.B) (shape, int) {
	b.Helper()
	name := cmp.Or(os.Getenv("KANBANOS_PERF_SHAPE"), shapes[0].name)
	i := slices.IndexFunc(shapes, func(s shape) bool { return s.name == name })
	if i < 0 {
		b.Fatalf("KANBANOS_PERF_SHAPE=%q: want default or large", name)
	}
	raw := os.Getenv("KANBANOS_PERF_CARDS")
	if raw == "" {
		return shapes[i], shapes[i].cards
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < minCards {
		b.Fatalf("KANBANOS_PERF_CARDS=%q: want a number of at least %d", raw, minCards)
	}
	return shapes[i], n
}

func buildBinaries(b *testing.B) string {
	b.Helper()
	dir := b.TempDir()
	build := exec.Command("go", "build", "-o", dir, "./cmd/server", "./cmd/migrate", "./cmd/worker")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		b.Fatalf("go build: %v\n%s", err, out)
	}
	return dir
}

// createDatabase creates the database dsn names and drops it when the
// benchmark ends. An existing database is refused, never reused, so the
// harness cannot write to (or drop) anything it did not create itself.
// KANBANOS_PERF_KEEP=1 leaves the database for EXPLAIN by hand.
func createDatabase(ctx context.Context, b *testing.B, dsn string) {
	b.Helper()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		b.Fatalf("DATABASE_URL: %v", err)
	}
	name := pgx.Identifier{cfg.Database}.Sanitize()
	cfg.Database = "postgres"
	admin := func(sql string) error {
		conn, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			return err
		}
		defer conn.Close(ctx)
		_, err = conn.Exec(ctx, sql)
		return err
	}
	if err := admin("CREATE DATABASE " + name); err != nil {
		b.Fatalf("create %s (it must not exist yet; drop it if an interrupted run left it behind): %v", name, err)
	}
	b.Cleanup(func() {
		if os.Getenv("KANBANOS_PERF_KEEP") == "1" {
			b.Logf("kept database %s; drop it when done", name)
			return
		}
		if err := admin("DROP DATABASE " + name + " WITH (FORCE)"); err != nil {
			b.Errorf("drop %s: %v", name, err)
		}
	})
}

type apiClient struct {
	base, token string
	http        *http.Client
	db          *pgx.Conn // the harness's own connection
}

type request struct {
	method, path, body string
	status             int // expected; 0 means 200
}

func get(path string) request { return request{method: http.MethodGet, path: path} }

// process is a KanbanOS binary under test. It is stopped at the latest when the
// benchmark that started it ends, and its log is shown if it wrote one.
type process struct {
	exited chan struct{}
	stop   func()
}

func startProcess(b *testing.B, bin string, env ...string) process {
	b.Helper()
	var log bytes.Buffer
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "AUTH_SECRET="+authSecret, "METRICS_ADDR=off", "PPROF_ADDR=off", "LOG_LEVEL=warn",
		"STORAGE_DRIVER=local", "STORAGE_LOCAL_DIR="+b.TempDir())
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		b.Fatalf("start %s: %v", filepath.Base(bin), err)
	}
	p := process{exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(p.exited)
	}()
	p.stop = sync.OnceFunc(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-p.exited:
		case <-time.After(15 * time.Second):
			_ = cmd.Process.Kill()
			<-p.exited
		}
		if log.Len() > 0 {
			b.Logf("%s log:\n%s", filepath.Base(bin), log.String())
		}
	})
	b.Cleanup(p.stop)
	return p
}

// startServer runs the server binary on a free loopback port until the
// benchmark ends and returns a client signed in as the seeded tenant admin.
func startServer(b *testing.B, bin, dsn string, env ...string) *apiClient {
	b.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()

	server := startProcess(b, bin, append(env, "DATABASE_URL="+dsn, "HTTP_ADDR="+addr, "MCP_HTTP_ENABLED=false")...)

	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: seedHumanID, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human",
	}, 24*time.Hour)
	if err != nil {
		b.Fatal(err)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 256
	c := &apiClient{base: "http://" + addr + "/api/v1", token: token,
		http: &http.Client{Transport: transport, Timeout: 2 * time.Minute}}
	b.Cleanup(transport.CloseIdleConnections)

	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := c.do(get("/health")); err == nil {
			return c
		} else if time.Now().After(deadline) {
			b.Fatalf("server not healthy: %v", err)
		}
		select {
		case <-server.exited:
			b.Fatal("server exited during startup")
		default:
		}
	}
}

// do sends one request and reads the whole body; an unexpected status is an error.
func (c *apiClient) do(r request) ([]byte, error) {
	req, err := http.NewRequest(r.method, c.base+r.path, bytes.NewBufferString(r.body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != cmp.Or(r.status, http.StatusOK) {
		return nil, fmt.Errorf("%s %s: status %d: %.300s", r.method, r.path, res.StatusCode, body)
	}
	return body, nil
}

// expect fails the benchmark unless the response has at least want markers.
func (c *apiClient) expect(b *testing.B, r request, marker string, want int) {
	b.Helper()
	body, err := c.do(r)
	if err != nil {
		b.Fatal(err)
	}
	if got := bytes.Count(body, []byte(marker)); got < want {
		b.Fatalf("%s: %d times %s in the response, want at least %d", r.path, got, marker, want)
	}
}

// buffersPerRequest returns how many 8 kB pages PostgreSQL reads for one request,
// from its cache or the disk. Unlike a time, the number hardly depends on what
// else the machine does.
//
// A backend adds its counts to pg_stat_database when a statement ends more than
// a second after it last did so. So a request after a pause publishes what came
// before it, and two such requests delimit the ones between them. That needs a
// server with a single connection, which the budget modes start. Otherwise the
// number is approximate: a second connection can publish a path's pages while a
// later path is counted.
func (c *apiClient) buffersPerRequest(b *testing.B, next func(i int) request) float64 {
	b.Helper()
	const requests = 6 // every search term twice, with the closing request
	settle := func(i int) int64 {
		time.Sleep(1100 * time.Millisecond)
		if _, err := c.do(next(i)); err != nil {
			b.Fatal(err)
		}
		return buffersRead(b, c.db)
	}
	before := settle(0)
	for i := 1; i < requests; i++ {
		if _, err := c.do(next(i)); err != nil {
			b.Fatal(err)
		}
	}
	return float64(settle(0)-before) / requests
}

// buffersRead is the running total of pages read in the database.
func buffersRead(b *testing.B, conn *pgx.Conn) int64 {
	b.Helper()
	var n int64
	if err := conn.QueryRow(context.Background(),
		`SELECT blks_hit + blks_read FROM pg_stat_database WHERE datname = current_database()`).Scan(&n); err != nil {
		b.Fatal(err)
	}
	return n
}

// drainOutbox adds n events, runs the worker until it has handled them all and
// returns its rate, from the first event to the last, and the pages read per
// event. Each event is a card's assignment, which goes through every consumer.
func drainOutbox(b *testing.B, conn *pgx.Conn, bin, dsn string, n int) (rate, buffers float64) {
	b.Helper()
	ctx := context.Background()
	// Leave out what the measured writes put into the outbox.
	if _, err := conn.Exec(ctx, `UPDATE domain_events SET published_at = now() WHERE published_at IS NULL`); err != nil {
		b.Fatal(err)
	}
	var last int64
	if err := conn.QueryRow(ctx, `SELECT max(seq) FROM domain_events`).Scan(&last); err != nil {
		b.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `
		INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, actor_type, actor_id, payload)
		SELECT gen_random_uuid(), tenant_id, 'task.assigned', 'task', id::text, 'human', $2, jsonb_build_object('assignee_ids', jsonb_build_array($3::text))
		FROM (SELECT * FROM tasks ORDER BY number LIMIT 2000) t, generate_series(0, $1::int / 2000) round
		ORDER BY round, number LIMIT $1`, n, seedHumanID, seedHuman2ID); err != nil {
		b.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	before := buffersRead(b, conn)
	worker := startProcess(b, bin, "DATABASE_URL="+dsn, "STORAGE_GC_ENABLED=false")
	for left := 1; left > 0; time.Sleep(200 * time.Millisecond) {
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM domain_events WHERE published_at IS NULL`).Scan(&left); err != nil {
			b.Fatal(err)
		}
		select {
		case <-worker.exited:
			b.Fatal("worker exited early")
		default:
		}
	}
	worker.stop() // its backends publish their counts when they exit
	time.Sleep(200 * time.Millisecond)
	buffers = float64(buffersRead(b, conn)-before) / float64(n)
	if err := conn.QueryRow(ctx, `
		SELECT count(*) / GREATEST(extract(epoch FROM max(published_at) - min(published_at)), 0.001)
		FROM domain_events WHERE seq > $1`, last).Scan(&rate); err != nil {
		b.Fatal(err)
	}
	return rate, buffers
}

// measure sends b.N requests from GOMAXPROCS closed-loop clients and reports
// throughput and latency percentiles. next receives the request's sequence
// number within the round.
func (c *apiClient) measure(b *testing.B, next func(i int) request) {
	var (
		seq       atomic.Int64
		mu        sync.Mutex
		latencies = make([]time.Duration, 0, b.N)
	)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		var own []time.Duration
		for pb.Next() {
			r := next(int(seq.Add(1) - 1))
			start := time.Now()
			if _, err := c.do(r); err != nil {
				b.Error(err)
				return
			}
			own = append(own, time.Since(start))
		}
		mu.Lock()
		latencies = append(latencies, own...)
		mu.Unlock()
	})
	b.StopTimer()
	if b.Failed() {
		return
	}
	slices.Sort(latencies)
	b.ReportMetric(0, "ns/op") // wall time / N; misleading next to latencies
	b.ReportMetric(float64(len(latencies))/b.Elapsed().Seconds(), "req/s")
	for _, p := range []int{50, 95, 99} {
		b.ReportMetric(float64(percentile(latencies, p))/float64(time.Millisecond), fmt.Sprintf("p%d-ms", p))
	}
}

// percentile returns the nearest-rank percentile of sorted, non-empty samples.
func percentile(sorted []time.Duration, p int) time.Duration {
	rank := int(math.Ceil(float64(p) / 100 * float64(len(sorted))))
	return sorted[max(rank, 1)-1]
}

func TestPercentile(t *testing.T) {
	samples := make([]time.Duration, 100)
	for i := range samples {
		samples[i] = time.Duration(i + 1)
	}
	for p, want := range map[int]time.Duration{50: 50, 95: 95, 99: 99, 100: 100} {
		if got := percentile(samples, p); got != want {
			t.Errorf("p%d of 1..100 = %d, want %d", p, got, want)
		}
	}
	if got := percentile([]time.Duration{7}, 50); got != 7 {
		t.Errorf("p50 of one sample = %d, want 7", got)
	}
}
