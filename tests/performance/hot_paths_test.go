// Package performance measures the hot API paths of the real server binary
// against a seeded PostgreSQL. See docs/development/api-performance.md.
package performance

import (
	"bytes"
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
	cards := cardCount(b)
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
	data := seedDataset(ctx, b, conn, cards)
	var pgVersion string
	if err := conn.QueryRow(ctx, `SHOW server_version`).Scan(&pgVersion); err != nil {
		b.Fatal(err)
	}
	api := startServer(b, filepath.Join(bin, "server"), dsn)

	// Go benchmark format configuration lines, which benchstat understands.
	fmt.Printf("cards: %d\nboards: %d\nboard-cards: %d\ndataset-md5: %s\ndatabase-size: %s\npostgres: %s\n",
		cards, seedBoards, cards/seedBoards, data.fingerprint, data.size, pgVersion)

	board := url.QueryEscape(data.boardID)
	// Terms of different selectivity: 1 in 11 cards, 1 in 77, and one card.
	searches := []string{"billing", "Fix login", "case " + strconv.Itoa(cards/2)}

	snapshot := get("/boards/" + board + "/snapshot?include_cancelled=true") // what the web board loads
	list := get("/tasks?limit=50&board_id=" + board)
	filtered := get("/tasks?limit=50&state=backlog&priority=high&tag=backend&board_id=" + board)
	search := func(i int) request {
		return get("/search?workspace_id=" + seedWorkspaceID + "&q=" + url.QueryEscape(searches[i%len(searches)]))
	}
	// An empty answer would still be a fast 200, so check the content once.
	// The snapshot asks for 1000 cards but the task page clamp returns 200.
	api.expect(b, snapshot, `"state_key":`, pagination.MaxLimit)
	api.expect(b, list, `"state_key":`, 50)
	api.expect(b, filtered, `"state_key":`, 1)
	for i := range searches {
		api.expect(b, search(i), `"type":"task"`, 1)
	}

	b.Run("board_snapshot", func(b *testing.B) { api.measure(b, func(int) request { return snapshot }) })
	b.Run("board_list", func(b *testing.B) { api.measure(b, func(int) request { return list }) })
	b.Run("filtered_list", func(b *testing.B) { api.measure(b, func(int) request { return filtered }) })
	b.Run("task_search", func(b *testing.B) { api.measure(b, search) })
	// Last, because it is the only path that writes. Each card alternates
	// between two states, so the run never uses the cards up; the position is
	// kept across the increasing b.N rounds of the benchmark.
	var moves atomic.Int64
	b.Run("transition", func(b *testing.B) {
		api.measure(b, func(int) request {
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
		})
	})
}

func cardCount(b *testing.B) int {
	b.Helper()
	raw := os.Getenv("KANBANOS_PERF_CARDS")
	if raw == "" {
		return defaultCards
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < minCards {
		b.Fatalf("KANBANOS_PERF_CARDS=%q: want a number of at least %d", raw, minCards)
	}
	return n
}

func buildBinaries(b *testing.B) string {
	b.Helper()
	dir := b.TempDir()
	build := exec.Command("go", "build", "-o", dir, "./cmd/server", "./cmd/migrate")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		b.Fatalf("go build: %v\n%s", err, out)
	}
	return dir
}

// createDatabase creates the database dsn names and drops it when the
// benchmark ends. An existing database is refused, never reused, so the
// harness cannot write to (or drop) anything it did not create itself.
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
		if err := admin("DROP DATABASE " + name + " WITH (FORCE)"); err != nil {
			b.Errorf("drop %s: %v", name, err)
		}
	})
}

type apiClient struct {
	base, token string
	http        *http.Client
}

type request struct{ method, path, body string }

func get(path string) request { return request{method: http.MethodGet, path: path} }

// startServer runs the server binary on a free loopback port until the
// benchmark ends and returns a client signed in as the seeded tenant admin.
func startServer(b *testing.B, bin, dsn string) *apiClient {
	b.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()

	var log bytes.Buffer
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "DATABASE_URL="+dsn, "HTTP_ADDR="+addr, "AUTH_SECRET="+authSecret,
		"METRICS_ADDR=off", "PPROF_ADDR=off", "MCP_HTTP_ENABLED=false", "LOG_LEVEL=warn",
		"STORAGE_DRIVER=local", "STORAGE_LOCAL_DIR="+b.TempDir())
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		b.Fatalf("start server: %v", err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	b.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(15 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
		}
		if log.Len() > 0 {
			b.Logf("server log:\n%s", log.String())
		}
	})

	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: seedHumanID, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human",
	}, 24*time.Hour)
	if err != nil {
		b.Fatal(err)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 256
	c := &apiClient{base: "http://" + addr + "/api/v1", token: token,
		http: &http.Client{Transport: transport, Timeout: 30 * time.Second}}
	b.Cleanup(transport.CloseIdleConnections)

	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := c.do(get("/health")); err == nil {
			return c
		} else if time.Now().After(deadline) {
			b.Fatalf("server not healthy: %v", err)
		}
		select {
		case <-exited:
			b.Fatal("server exited during startup")
		default:
		}
	}
}

// do sends one request and reads the whole body; anything but 200 is an error.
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
	if res.StatusCode != http.StatusOK {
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
		b.Fatalf("%s: %d cards in the response, want at least %d", r.path, got, want)
	}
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
