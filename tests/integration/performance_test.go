package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	appactivity "github.com/kanbanos/platform/internal/application/activity"
	appboard "github.com/kanbanos/platform/internal/application/board"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

const (
	seedHumanID = "a1000000-0000-4000-8000-000000000001"
)

func requireDatabase(t *testing.T, opts ...postgres.Option) (context.Context, *postgres.Store) {
	t.Helper()
	if os.Getenv("KANBANOS_INTEGRATION") != "1" {
		t.Skip("set KANBANOS_INTEGRATION=1 (plus a migrated+seeded Postgres) to run this test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	store, err := postgres.New(ctx, databaseURL(t), opts...)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(store.Close)
	return ctx, store
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func scalar[T any](ctx context.Context, t *testing.T, store *postgres.Store, sql string, args ...any) T {
	t.Helper()
	rows, err := store.Query(ctx, sql, args...)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	v, err := pgx.CollectExactlyOneRow(rows, pgx.RowTo[T])
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func mustExec(ctx context.Context, t *testing.T, store *postgres.Store, sql string, args ...any) {
	t.Helper()
	if _, err := store.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// TestWorkerIsIdleWithoutEventsAndWakesOnPublish runs the real worker binary
// with a poll interval far longer than the test, so only a notification can
// explain a prompt delivery.
func TestWorkerIsIdleWithoutEventsAndWakesOnPublish(t *testing.T) {
	ctx, store := requireDatabase(t)

	bin := filepath.Join(t.TempDir(), "worker")
	build := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/worker")
	build.Dir = filepath.Join("..", "..")
	build.Env = withGoPath(os.Environ())
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/worker: %v\n%s", err, out)
	}
	start := func(t *testing.T, poll string) {
		t.Helper()
		var log strings.Builder
		cmd := exec.CommandContext(ctx, bin)
		cmd.Env = append(os.Environ(), "DATABASE_URL="+databaseURL(t),
			"WORKER_POLL_INTERVAL="+poll, "METRICS_ADDR=127.0.0.1:0")
		cmd.Stdout, cmd.Stderr = &log, &log
		if err := cmd.Start(); err != nil {
			t.Fatalf("start worker: %v", err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			if err := cmd.Wait(); err != nil {
				t.Errorf("worker exit: %v", err)
			}
			if t.Failed() {
				t.Logf("worker log:\n%s", log.String())
			}
		})
		// Ready once it listens and the startup drain is finished.
		waitFor(t, 20*time.Second, "worker to listen and drain", func() bool {
			return scalar[bool](ctx, t, store, `
				SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND query LIKE 'LISTEN %')
				   AND NOT EXISTS (SELECT 1 FROM domain_events WHERE published_at IS NULL)`)
		})
	}

	t.Run("idle transactions", func(t *testing.T) {
		start(t, "2s")
		// Backends report their statistics with a delay of up to ten seconds
		// when idle; let the startup work be counted before measuring.
		time.Sleep(11 * time.Second)
		commits := func() int64 {
			return scalar[int64](ctx, t, store,
				`SELECT xact_commit FROM pg_stat_database WHERE datname=current_database()`)
		}
		// The counter covers the whole database, so autovacuum after the tests
		// before this one adds to it. That comes in bursts, whereas a worker that
		// is too busy is so in every window: the quietest one counts.
		vacuums := func() int64 {
			return scalar[int64](ctx, t, store,
				`SELECT COALESCE(sum(autovacuum_count + autoanalyze_count), 0)::bigint FROM pg_stat_all_tables`)
		}
		// Per 2 s: one outbox fetch, one check of each delivery queue, and the
		// pool's pings before them; the rest is slack for this test's own queries.
		const window, limit = 20 * time.Second, 5
		tps := math.Inf(1)
		for try := 0; try < 3 && tps > limit; try++ {
			before, vacuumed := commits(), vacuums()
			time.Sleep(window)
			now := float64(commits()-before) / window.Seconds()
			t.Logf("idle worker: %.2f transactions per second, %d tables autovacuumed meanwhile", now, vacuums()-vacuumed)
			tps = min(tps, now)
		}
		if tps > limit {
			t.Errorf("idle worker causes %.2f transactions per second, want at most %d", tps, limit)
		}
	})

	t.Run("wakes on publish", func(t *testing.T) {
		start(t, "1h")
		publisher := postgres.NewOutboxPublisher(store)
		best := time.Hour
		for range 5 {
			evt := devent.New(seedTenantID, "test.kos_imp_35", "test", id.NewID(), "system", "system", nil)
			if err := store.InTx(ctx, func(tx context.Context) error { return publisher.Publish(tx, evt) }); err != nil {
				t.Fatalf("publish: %v", err)
			}
			committed := time.Now()
			waitFor(t, 5*time.Second, "event to be consumed", func() bool {
				return scalar[bool](ctx, t, store, `SELECT published_at IS NOT NULL FROM domain_events WHERE id=$1`, evt.ID)
			})
			took := time.Since(committed)
			t.Logf("consumed %v after commit", took)
			best = min(best, took)
			if took > 250*time.Millisecond {
				t.Errorf("event consumed after %v, want under 250ms", took)
			}
		}
		t.Logf("fastest: %v", best)
	})
}

func waitFor(t *testing.T, limit time.Duration, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); ; time.Sleep(5 * time.Millisecond) {
		if done() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %s", limit, what)
		}
	}
}

func TestListenerDeliversCommittedEventsAndReconnects(t *testing.T) {
	ctx, store := requireDatabase(t)
	const other = "kanbanos_test_kos_imp_35"
	listener := store.NewListener(quietLogger(), postgres.EventsChannel, other)
	first := listener.Subscribe(postgres.EventsChannel, nil)
	second := listener.Subscribe(postgres.EventsChannel, nil)
	mine := listener.Subscribe(other, func(payload string) bool { return payload == "mine" })
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { listener.Run(runCtx); close(done) }()
	defer func() { stop(); <-done }()

	notified := func(sub *postgres.Subscription, wait time.Duration) bool {
		t.Helper()
		ok, err := sub.Wait(ctx, wait)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for _, sub := range []*postgres.Subscription{first, second, mine} {
		if !notified(sub, 10*time.Second) {
			t.Fatal("waiters must be woken once LISTEN is active")
		}
	}

	publisher := postgres.NewOutboxPublisher(store)
	publish := func(tx context.Context) error {
		return publisher.Publish(tx, devent.New(seedTenantID, "test.kos_imp_35", "test", id.NewID(), "system", "system", nil))
	}
	if err := store.InTx(ctx, func(tx context.Context) error {
		if err := publish(tx); err != nil {
			return err
		}
		if notified(first, 300*time.Millisecond) {
			t.Error("notified before the publishing transaction committed")
		}
		return nil
	}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if !notified(first, 5*time.Second) || !notified(second, 5*time.Second) {
		t.Error("a committed event must wake every waiter on the channel")
	}

	rollback := fmt.Errorf("roll back")
	if err := store.InTx(ctx, func(tx context.Context) error {
		if err := publish(tx); err != nil {
			return err
		}
		return rollback
	}); err != rollback {
		t.Fatalf("InTx = %v, want the rollback error", err)
	}
	if notified(first, 300*time.Millisecond) {
		t.Error("a rolled back event must not notify")
	}

	mustExec(ctx, t, store, `SELECT pg_notify($1, 'other')`, other)
	if notified(mine, 300*time.Millisecond) {
		t.Error("the payload filter must hold back other payloads")
	}
	mustExec(ctx, t, store, `SELECT pg_notify($1, 'mine')`, other)
	if !notified(mine, 5*time.Second) {
		t.Error("the matching payload must be delivered")
	}

	// Lose the connection: waiters are woken by the reconnect and
	// notifications flow again.
	killed := scalar[int64](ctx, t, store, `
		SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity
		WHERE datname=current_database() AND query = 'LISTEN "`+other+`"'`)
	if killed != 1 {
		t.Fatalf("terminated %d listener connections, want the single shared one", killed)
	}
	if !notified(mine, 10*time.Second) {
		t.Fatal("waiters must be woken after a reconnect")
	}
	mustExec(ctx, t, store, `SELECT pg_notify($1, 'mine')`, other)
	if !notified(mine, 5*time.Second) {
		t.Error("notifications must be delivered on the new connection")
	}
}

type feedEntry struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Action     string    `json:"action"`
	TaskID     string    `json:"task_id"`
	TaskTitle  string    `json:"task_title"`
	ActorName  string    `json:"actor_name"`
	Summary    string    `json:"summary"`
	OccurredAt time.Time `json:"occurred_at"`
}

func TestBoardActivityFeed(t *testing.T) {
	ctx, store := requireDatabase(t)

	board, otherBoard, task, otherTask := id.NewID(), id.NewID(), id.NewID(), id.NewID()
	for i, b := range []string{board, otherBoard} {
		mustExec(ctx, t, store, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
			VALUES ($1::uuid,$2,$3,$4,'Feed test','software_dev','test')`, b, seedTenantID, seedWorkspaceID, "feed-"+b)
		mustExec(ctx, t, store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id)
			SELECT $1,$2,$3, COALESCE(max(number),0)+1,'task',$4,'software_dev',1,'backlog','test',$5 FROM tasks WHERE workspace_id=$3`,
			[]string{task, otherTask}[i], seedTenantID, seedWorkspaceID, fmt.Sprintf("Feed task %d", i), b)
	}
	t.Cleanup(func() {
		clean := context.Background()
		for _, sql := range []string{
			`DELETE FROM workflow_transition_history WHERE task_id = ANY($1::uuid[])`,
			`DELETE FROM domain_events WHERE aggregate_id = ANY($1::text[])`,
			`DELETE FROM tasks WHERE id = ANY($1::uuid[])`,
			`DELETE FROM agent_presence_events WHERE board_ids ?| $1::text[]`,
			`DELETE FROM board_definitions WHERE id = ANY($1::uuid[])`,
		} {
			if _, err := store.Exec(clean, sql, []string{task, otherTask, board, otherBoard}); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})

	at := func(minute int) time.Time { return time.Date(2026, 6, 1, 12, minute, 0, 0, time.UTC) }
	event := func(eventType, taskID string, minute int) {
		mustExec(ctx, t, store, `INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, occurred_at, published_at)
			VALUES ($1,$2,$3,'task',$4,$5,now())`, id.NewID(), seedTenantID, eventType, taskID, at(minute))
	}
	presence := func(minute int, boards ...string) {
		raw, _ := json.Marshal(boards)
		mustExec(ctx, t, store, `INSERT INTO agent_presence_events (id, tenant_id, agent_id, status, active_task_count, board_ids, at)
			VALUES ($1,$2,$3,'busy',1,$4,$5)`, id.NewID(), seedTenantID, seedAgentID, string(raw), at(minute))
	}
	// Oldest to newest on the board under test: 1 created, 2 transition,
	// 3 comment, 4 presence, 5 comment resolved, then 6 updates in one minute.
	event("task.created", task, 1)
	mustExec(ctx, t, store, `INSERT INTO workflow_transition_history (id, tenant_id, task_id, workflow_key, workflow_version, from_state, to_state, actor_type, actor_id, at)
		VALUES ($1,$2,$3,'software_dev',1,'backlog','ready','human',$4,$5)`, id.NewID(), seedTenantID, task, seedHumanID, at(2))
	event("task.transitioned", task, 2) // the transition row already covers it
	mustExec(ctx, t, store, `INSERT INTO task_comments (id, tenant_id, task_id, author_id, body, created_at, resolved_at, resolved_by)
		VALUES ($1,$2,$3,$4,'looks good',$5,$6,$4)`, id.NewID(), seedTenantID, task, seedHumanID, at(3), at(5))
	event("comment.created", task, 3) // the comment row already covers it
	presence(4, otherBoard, board)
	for range 6 {
		event("task.updated", task, 6)
	}
	// None of these belong to the board.
	event("task.updated", otherTask, 7)
	presence(7, otherBoard)

	srv := httptest.NewServer(httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger: quietLogger(), Store: store,
		Boards:   appboard.NewService(postgres.NewBoardRepo(store), nil, nil, apppolicy.NewService(postgres.NewPolicyRepo(store))),
		Activity: appactivity.NewService(postgres.NewActivityRepo(store), policytest.AllowAll{}),
	}).Handler())
	defer srv.Close()
	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: seedHumanID, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human",
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	get := func(limit, offset int, exact bool) (entries []feedEntry, total int) {
		t.Helper()
		path := fmt.Sprintf("%s/api/v1/boards/%s/activity?limit=%d&offset=%d", srv.URL, board, limit, offset)
		if exact {
			path += "&count=exact"
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("activity status = %d: %s", resp.StatusCode, raw)
		}
		var body struct {
			Data []feedEntry `json:"data"`
			Meta struct {
				Total int `json:"total"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		return body.Data, body.Meta.Total
	}

	const want = 11
	all, total := get(50, 0, true)
	if total != want || len(all) != want {
		t.Fatalf("feed has %d entries and total %d, want %d: %+v", len(all), total, want, all)
	}
	got := []string{}
	for _, e := range all[6:] {
		got = append(got, e.Kind+" "+e.Action+" "+e.Summary)
	}
	if wantTail := []string{
		"comment comment.resolved resolved: looks good",
		"presence agent.presence busy (1 active)",
		"comment comment.created looks good",
		"transition task.transitioned backlog -> ready",
		"task_event task.created task.created",
	}; !slices.Equal(got, wantTail) {
		t.Errorf("oldest entries:\n got %q\nwant %q", got, wantTail)
	}
	for _, e := range all {
		if e.Kind == "presence" {
			if e.ActorName == "" || e.TaskID != "" {
				t.Errorf("presence entry = %+v, want an actor name and no task", e)
			}
		} else if e.TaskID != task || e.TaskTitle != "Feed task 0" {
			t.Errorf("entry belongs to task %q %q, want %q", e.TaskID, e.TaskTitle, task)
		}
	}

	// Pages cut through the six equal timestamps and must neither repeat nor
	// skip entries.
	var paged []feedEntry
	for offset := 0; offset < want+4; offset += 4 {
		page, total := get(4, offset, true)
		if total != want {
			t.Errorf("total at offset %d = %d, want %d", offset, total, want)
		}
		if wantLen := max(0, min(4, want-offset)); len(page) != wantLen {
			t.Errorf("page at offset %d has %d entries, want %d", offset, len(page), wantLen)
		}
		paged = append(paged, page...)
	}
	if !slices.Equal(paged, all) {
		t.Errorf("concatenated pages differ from the full feed:\n got %+v\nwant %+v", paged, all)
	}

	// Without count=exact the total is a lower bound: a full page reports one
	// more than it returned so offset pagination can continue, while a short
	// page proves the end and is exact.
	if _, total := get(4, 0, false); total != 5 {
		t.Errorf("default total for a full page = %d, want 5", total)
	}
	if _, total := get(50, 0, false); total != want {
		t.Errorf("default total for a short page = %d, want %d", total, want)
	}
}
