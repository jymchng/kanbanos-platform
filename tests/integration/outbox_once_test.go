package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
)

// These tests run the real worker binary, so they cover the consume path as it
// is deployed.

func buildWorker(ctx context.Context, tb testing.TB) string {
	tb.Helper()
	bin := filepath.Join(tb.TempDir(), "worker")
	build := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/worker")
	build.Dir = filepath.Join("..", "..")
	build.Env = withGoPath(os.Environ())
	if out, err := build.CombinedOutput(); err != nil {
		tb.Fatalf("go build ./cmd/worker: %v\n%s", err, out)
	}
	return bin
}

// runWorker starts the binary; stop signals it, waits until it has ended and
// returns its log.
func runWorker(ctx context.Context, tb testing.TB, bin string) (stop func(syscall.Signal) string) {
	tb.Helper()
	var log strings.Builder
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(os.Environ(), "DATABASE_URL="+databaseURL(tb),
		"WORKER_POLL_INTERVAL=100ms", "METRICS_ADDR=127.0.0.1:0", "STORAGE_GC_ENABLED=false")
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		tb.Fatalf("start worker: %v", err)
	}
	ended := false
	stop = func(sig syscall.Signal) string {
		if !ended {
			ended = true
			_ = cmd.Process.Signal(sig)
			_ = cmd.Wait()
		}
		return log.String()
	}
	tb.Cleanup(func() {
		stop(syscall.SIGTERM)
		if tb.Failed() {
			tb.Logf("worker log:\n%s", log.String())
		}
	})
	return stop
}

// assignment publishes task.assigned, the event with the most consumers here:
// a notification, a rule, a webhook and an agent subscription.
func assignment(ctx context.Context, tb testing.TB, store *postgres.Store, taskID, title string, assignees ...string) devent.Event {
	tb.Helper()
	payload, _ := json.Marshal(map[string]any{"assignee_ids": assignees, "title": title})
	evt := devent.New(seedTenantID, devent.TypeTaskAssigned, "task", taskID, "human", seedHumanID, payload)
	if err := postgres.NewOutboxPublisher(store).Publish(ctx, evt); err != nil {
		tb.Fatal(err)
	}
	return evt
}

func assignmentRule(ctx context.Context, t *testing.T, store *postgres.Store, title, action string) (ruleID string) {
	t.Helper()
	ruleID = id.NewID()
	mustExec(ctx, t, store, `
		INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, conditions, actions, created_by)
		VALUES ($1::uuid,$2,'outbox-once-'||$1::text,'outbox once','{"type":"task_assigned"}',
			jsonb_build_array(jsonb_build_object('type','field','field','title','op','equals','value',$3::text)),
			jsonb_build_array($4::jsonb),$5)`, ruleID, seedTenantID, title, action, seedHumanID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, ruleID)
	})
	return ruleID
}

func assignmentWebhook(ctx context.Context, t *testing.T, store *postgres.Store) {
	t.Helper()
	endpoint := id.NewID()
	// Loopback is refused, so nothing is sent; the queued rows are what counts.
	mustExec(ctx, t, store, `INSERT INTO webhook_endpoints (id, tenant_id, url, secret_hash, secret, events, active)
		VALUES ($1,$2,'http://127.0.0.1:1','','s','["task.assigned"]'::jsonb,true)`, endpoint, seedTenantID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM webhook_endpoints WHERE id=$1`, endpoint)
	})
}

func waitConsumed(ctx context.Context, tb testing.TB, store *postgres.Store, events ...devent.Event) {
	tb.Helper()
	ids := make([]string, len(events))
	for i, e := range events {
		ids[i] = e.ID
	}
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(10 * time.Millisecond) {
		var open int
		rows, err := store.Query(ctx, `SELECT count(*)::int FROM domain_events WHERE id = ANY($1) AND published_at IS NULL`, ids)
		if err != nil {
			tb.Fatal(err)
		}
		for rows.Next() {
			_ = rows.Scan(&open)
		}
		rows.Close()
		if open == 0 {
			return
		}
		if time.Now().After(deadline) {
			tb.Fatalf("%d events were not consumed", open)
		}
	}
}

func TestStoppingMidBatchDoesNotRepeatEffects(t *testing.T) {
	ctx, store := requireDatabase(t)
	bin := buildWorker(ctx, t)
	for name, signal := range map[string]syscall.Signal{"terminated": syscall.SIGTERM, "killed": syscall.SIGKILL} {
		t.Run(name, func(t *testing.T) {
			_, tasks := fixtureBoard(t, ctx, store, 3)
			mustExec(ctx, t, store, `INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state)
				VALUES ($1,$2,'software_dev',1,$3,'backlog')`, id.NewID(), seedTenantID, tasks[1])
			assignmentWebhook(ctx, t, store)
			comment := assignmentRule(ctx, t, store, "first", `{"type":"create_comment","config":{"body":"hello"}}`)
			move := assignmentRule(ctx, t, store, "second", `{"type":"change_status","config":{"transition_key":"ready_it"}}`)

			events := []devent.Event{
				assignment(ctx, t, store, tasks[0], "first", seedHumanID),
				assignment(ctx, t, store, tasks[1], "second", seedHumanID),
				assignment(ctx, t, store, tasks[2], "third", seedHumanID),
			}
			// Hold the second card, so that the worker stops in the middle.
			holder, err := pgx.Connect(ctx, databaseURL(t))
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Close(context.Background())
			if _, err := holder.Exec(ctx, `BEGIN`); err != nil {
				t.Fatal(err)
			}
			if _, err := holder.Exec(ctx, `SELECT 1 FROM tasks WHERE id=$1 FOR UPDATE`, tasks[1]); err != nil {
				t.Fatal(err)
			}
			stop := runWorker(ctx, t, bin)
			waitFor(t, 20*time.Second, "the worker to reach the second event", func() bool {
				return scalar[bool](ctx, t, store, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
					WHERE datname=current_database() AND wait_event_type='Lock' AND query ILIKE '%UPDATE tasks%')`)
			})
			stop(signal)
			if _, err := holder.Exec(ctx, `ROLLBACK`); err != nil {
				t.Fatal(err)
			}

			runWorker(ctx, t, bin)
			waitConsumed(ctx, t, store, events...)
			for i, evt := range events {
				for what, sql := range map[string]string{
					"notifications":      `SELECT count(*)::int FROM notifications WHERE resource_id=$1 AND type='task.assigned'`,
					"webhook deliveries": `SELECT count(*)::int FROM webhook_deliveries WHERE event_id=$1`,
				} {
					arg := tasks[i]
					if what == "webhook deliveries" {
						arg = evt.ID
					}
					if n := scalar[int](ctx, t, store, sql, arg); n != 1 {
						t.Errorf("event %d: %s = %d, want 1", i+1, what, n)
					}
				}
			}
			if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM task_comments WHERE task_id=$1`, tasks[0]); n != 1 {
				t.Errorf("automation comments = %d, want 1", n)
			}
			if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM workflow_transition_history WHERE task_id=$1`, tasks[1]); n != 1 {
				t.Errorf("automation transitions = %d, want 1", n)
			}
			for what, rule := range map[string]string{"comment": comment, "move": move} {
				if got := scalar[string](ctx, t, store, `SELECT coalesce(string_agg(concat_ws(' ', status, nullif(error, '')), ', '), '') FROM automation_runs WHERE automation_id=$1`, rule); got != "completed" {
					t.Errorf("runs of the %s rule = %q, want one completed", what, got)
				}
			}
		})
	}
}

// A failure keeps its present meaning: the consumer that failed is logged and
// not retried, and everything else happens once.
func TestFailingEventNeitherRepeatsNorBlocksOthers(t *testing.T) {
	ctx, store := requireDatabase(t)
	_, tasks := fixtureBoard(t, ctx, store, 3)
	assignmentWebhook(ctx, t, store)
	// The transition does not exist from the card's state, so the action fails.
	broken := assignmentRule(ctx, t, store, "broken", `{"type":"change_status","config":{"transition_key":"complete"}}`)
	events := []devent.Event{
		assignment(ctx, t, store, tasks[0], "before", seedHumanID),
		// PostgreSQL rejects the second recipient, which is not a UUID.
		assignment(ctx, t, store, tasks[1], "broken", seedHumanID, "not-a-uuid"),
		assignment(ctx, t, store, tasks[2], "after", seedHumanID),
	}
	runWorker(ctx, t, buildWorker(ctx, t))
	waitConsumed(ctx, t, store, events...)
	time.Sleep(300 * time.Millisecond) // three more polls
	for i, evt := range events {
		if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM notifications WHERE resource_id=$1`, tasks[i]); n != 1 {
			t.Errorf("event %d: notifications = %d, want 1", i+1, n)
		}
		if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM webhook_deliveries WHERE event_id=$1`, evt.ID); n != 1 {
			t.Errorf("event %d: webhook deliveries = %d, want 1", i+1, n)
		}
	}
	if got := scalar[string](ctx, t, store, `SELECT coalesce(string_agg(concat_ws(' ', status, nullif(error, '')), ', '), '') FROM automation_runs WHERE automation_id=$1`, broken); !strings.HasPrefix(got, "failed") || strings.Contains(got, ", ") {
		t.Errorf("runs of the broken rule = %q, want one failed", got)
	}
}

// An event whose handling always loses its database connection is set aside
// after a few attempts, stays visible and is handled once the cause is gone.
func TestEventThatLosesItsConnectionDoesNotBlockOthers(t *testing.T) {
	ctx, store := requireDatabase(t)
	_, tasks := fixtureBoard(t, ctx, store, 2)
	remove := func() {
		_, _ = store.Exec(context.Background(), `DROP TRIGGER IF EXISTS outbox_once_kill ON notifications`)
		_, _ = store.Exec(context.Background(), `DROP FUNCTION IF EXISTS outbox_once_kill()`)
	}
	t.Cleanup(remove)
	mustExec(ctx, t, store, `CREATE OR REPLACE FUNCTION outbox_once_kill() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN PERFORM pg_terminate_backend(pg_backend_pid()); RETURN NEW; END $$`)
	mustExec(ctx, t, store, fmt.Sprintf(`CREATE TRIGGER outbox_once_kill BEFORE INSERT ON notifications
		FOR EACH ROW WHEN (NEW.resource_id = '%s') EXECUTE FUNCTION outbox_once_kill()`, tasks[0]))

	bad := assignment(ctx, t, store, tasks[0], "bad", seedHumanID)
	later := assignment(ctx, t, store, tasks[0], "later", seedHumanID)
	other := assignment(ctx, t, store, tasks[1], "other", seedHumanID)
	stop := runWorker(ctx, t, buildWorker(ctx, t))
	waitConsumed(ctx, t, store, other)
	if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM domain_events WHERE aggregate_id=$1 AND published_at IS NULL`, tasks[0]); n != 2 {
		t.Errorf("unpublished events of the failing card = %d, want both", n)
	}

	remove()
	waitConsumed(ctx, t, store, bad, later)
	if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM notifications WHERE resource_id=$1`, tasks[0]); n != 2 {
		t.Errorf("notifications of the failing card = %d, want one per event", n)
	}
	log := stop(syscall.SIGTERM)
	for _, want := range []string{`"handling an event failed"`, bad.ID, `"failures":3,"set_aside":true`} {
		if !strings.Contains(log, want) {
			t.Errorf("the log does not contain %s", want)
		}
	}
	if t.Failed() {
		t.Log(log)
	}
}

// Three workers share the queue, and one card's events are handled in order.
func TestThreeWorkersHandleEachEventOnce(t *testing.T) {
	ctx, store := requireDatabase(t)
	_, tasks := fixtureBoard(t, ctx, store, 4)
	assignmentWebhook(ctx, t, store)
	const perTask = 50
	var events []devent.Event
	for n := range perTask {
		for _, task := range tasks {
			events = append(events, assignment(ctx, t, store, task, fmt.Sprint(n), seedHumanID))
		}
	}
	bin := buildWorker(ctx, t)
	for range 3 {
		runWorker(ctx, t, bin)
	}
	waitConsumed(ctx, t, store, events...)
	for _, task := range tasks {
		if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM notifications WHERE resource_id=$1`, task); n != perTask {
			t.Errorf("notifications = %d, want %d", n, perTask)
		}
		if !scalar[bool](ctx, t, store, `
			SELECT count(*) = $2 AND bool_and(seq > coalesce(earlier, 0)) FROM (
				SELECT e.seq, lag(e.seq) OVER (ORDER BY d.created_at) AS earlier
				FROM webhook_deliveries d JOIN domain_events e ON e.id::text = d.event_id
				WHERE e.aggregate_id = $1) o`, task, perTask) {
			t.Error("a card's webhooks were not queued once each and in event order")
		}
	}
}

// BenchmarkOutboxDrain reports how fast the worker binary drains a backlog of
// assignments, each with a notification and a webhook delivery.
func BenchmarkOutboxDrain(b *testing.B) {
	if os.Getenv("KANBANOS_INTEGRATION") != "1" {
		b.Skip("needs KANBANOS_INTEGRATION=1 and a migrated Postgres")
	}
	ctx := context.Background()
	store, err := postgres.New(ctx, databaseURL(b))
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	benchExec(ctx, b, store, `UPDATE domain_events SET published_at=now() WHERE published_at IS NULL`)
	endpoint := id.NewID()
	benchExec(ctx, b, store, `INSERT INTO webhook_endpoints (id, tenant_id, url, secret_hash, secret, events, active)
		VALUES ($1,$2,'http://127.0.0.1:1','','s','["task.assigned"]'::jsonb,true)`, endpoint, seedTenantID)
	defer func() {
		benchExec(ctx, b, store, `DELETE FROM webhook_endpoints WHERE id=$1`, endpoint)
		benchExec(ctx, b, store, `DELETE FROM notifications WHERE title='Task assigned to you' AND body='bench'`)
	}()
	bin := buildWorker(ctx, b)
	const events = 1000
	for b.Loop() {
		b.StopTimer()
		var last devent.Event
		for range events {
			last = assignment(ctx, b, store, id.NewID(), "bench", seedHumanID)
		}
		b.StartTimer()
		stop := runWorker(ctx, b, bin)
		waitConsumed(ctx, b, store, last)
		b.StopTimer()
		stop(syscall.SIGTERM)
		b.StartTimer()
	}
	b.ReportMetric(float64(events*b.N)/b.Elapsed().Seconds(), "events/s")
	b.ReportMetric(b.Elapsed().Seconds()*1000*outboxBatch/float64(events*b.N), "ms/50-events")
}

// outboxBatch is the worker's batch size (cmd/worker/main.go).
const outboxBatch = 50
