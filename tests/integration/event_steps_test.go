package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kanbanos/platform/internal/application/eventsteps"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

// TestSchemaListMatchesTheMigrations keeps schema.txt up to date.
func TestSchemaListMatchesTheMigrations(t *testing.T) {
	ctx, store := requireDatabase(t)
	const file = "../../internal/infrastructure/postgres/schema.txt"
	got := scalar[string](ctx, t, store, `
		SELECT string_agg(table_name || ' ' || column_name, E'\n' ORDER BY table_name COLLATE "C", column_name COLLATE "C") || E'\n'
		FROM information_schema.columns WHERE table_schema='public' AND table_name <> 'schema_migrations'
			AND table_name NOT LIKE '%\_probe'`)
	if os.Getenv("UPDATE_SCHEMA_LIST") == "1" {
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Error("schema.txt differs from the migrated database: run this test with UPDATE_SCHEMA_LIST=1 on a fresh one")
	}
}

// failures lists the kept parts of an event as "step part-is-set status attempts".
func failures(ctx context.Context, t *testing.T, store *postgres.Store, evt devent.Event) string {
	t.Helper()
	return scalar[string](ctx, t, store, `SELECT COALESCE(string_agg(concat_ws(' ', f.step, f.part, f.status, f.attempts), ', ' ORDER BY f.step, f.part), '')
		FROM event_step_failures f JOIN domain_events e ON e.seq=f.event_seq WHERE e.id=$1`, evt.ID)
}

func makeDue(ctx context.Context, t *testing.T, store *postgres.Store) {
	t.Helper()
	mustExec(ctx, t, store, `UPDATE event_step_failures SET next_attempt_at=now() - interval '1 second' WHERE status='retrying'`)
}

func onlyNewEvents(ctx context.Context, t *testing.T, store *postgres.Store) {
	t.Helper()
	mustExec(ctx, t, store, `UPDATE domain_events SET published_at=now() WHERE published_at IS NULL`)
	mustExec(ctx, t, store, `DELETE FROM event_step_failures`)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM event_step_failures`) })
}

// The real worker: one rule and one recipient of an event fail once.
func TestStepThatFailsOnceIsRepeatedAlone(t *testing.T) {
	ctx, store := requireDatabase(t)
	onlyNewEvents(ctx, t, store)
	const refused = "a1000000-0000-4000-8000-000000000002"
	_, tasks := fixtureBoard(t, ctx, store, 2)
	assignmentWebhook(ctx, t, store)
	works := assignmentRule(ctx, t, store, "both", `{"type":"create_comment","config":{"body":"works"}}`)
	fails := assignmentRule(ctx, t, store, "both", `{"type":"create_comment","config":{"body":"fails"}}`)
	// A person whom notifications cannot be stored for, and a rule whose runs
	// cannot.
	accept := func() {
		_, _ = store.Exec(context.Background(), `ALTER TABLE notifications DROP CONSTRAINT IF EXISTS refused_recipient`)
		_, _ = store.Exec(context.Background(), `ALTER TABLE automation_runs DROP CONSTRAINT IF EXISTS refused_rule`)
	}
	t.Cleanup(accept)
	mustExec(ctx, t, store, `ALTER TABLE notifications ADD CONSTRAINT refused_recipient CHECK (recipient_id::text <> '`+refused+`') NOT VALID`)
	mustExec(ctx, t, store, `ALTER TABLE automation_runs ADD CONSTRAINT refused_rule CHECK (automation_id::text <> '`+fails+`') NOT VALID`)

	evt := assignment(ctx, t, store, tasks[0], "both", refused, seedHumanID)
	later := assignment(ctx, t, store, tasks[0], "later", seedHumanID)
	other := assignment(ctx, t, store, tasks[1], "other", seedHumanID)
	runWorker(ctx, t, buildWorker(ctx, t))
	waitConsumed(ctx, t, store, evt, later, other)

	effects := func() string {
		return scalar[string](ctx, t, store, `SELECT concat_ws(' ',
			(SELECT count(*) FROM notifications WHERE resource_id=$1 AND recipient_id::text=$2),
			(SELECT count(*) FROM notifications WHERE resource_id=$1 AND recipient_id::text=$3),
			(SELECT count(*) FROM automation_runs WHERE automation_id::text=$4),
			(SELECT count(*) FROM automation_runs WHERE automation_id::text=$5),
			(SELECT count(*) FROM task_comments WHERE task_id::text=$1),
			(SELECT count(*) FROM webhook_deliveries WHERE event_id::text=$6))`, tasks[0], refused, seedHumanID, works, fails, evt.ID)
	}
	if got, want := failures(ctx, t, store, evt), "automation "+fails+" retrying 1, notification "+refused+" retrying 1"; got != want {
		t.Errorf("kept %q, want %q", got, want)
	}
	// The other recipient got one for each of the card's two events.
	if got := effects(); got != "0 2 1 0 1 1" {
		t.Errorf("effects before the retry = %q", got)
	}

	accept()
	makeDue(ctx, t, store)
	waitFor(t, 20*time.Second, "the retries", func() bool { return failures(ctx, t, store, evt) == "" })
	if got := effects(); got != "1 2 1 1 2 1" {
		t.Errorf("effects after the retry = %q, want the missing ones once and nothing twice", got)
	}
}

// steps builds a handler whose step "probe" has the parts "first" and "second".
// Each writes its name; second then calls fail.
func steps(store *postgres.Store, seen *[]string, fail func(ctx context.Context) error) *eventsteps.Handler {
	write := func(ctx context.Context, evt devent.Event, part string) error {
		_, err := store.Exec(ctx, `INSERT INTO event_step_probe (event, part) VALUES ($1,$2)`, evt.ID, part)
		return err
	}
	return eventsteps.NewHandler(postgres.NewEventStepRepo(store),
		func(_ context.Context, f devent.StepFailure, _ bool, _ error) { *seen = append(*seen, f.Part) },
		eventsteps.Step{Name: "probe", Run: func(ctx context.Context, evt devent.Event) error {
			for _, part := range []string{"first", "second"} {
				if err := devent.Part(ctx, part, func(ctx context.Context) error {
					if err := write(ctx, evt, part); err != nil {
						return err
					}
					if part == "first" {
						return nil
					}
					return errors.Join(write(ctx, evt, "second again"), fail(ctx))
				}); err != nil {
					return err
				}
			}
			return nil
		}},
		eventsteps.Step{Name: "after", Run: func(ctx context.Context, evt devent.Event) error {
			return devent.Part(ctx, "", func(ctx context.Context) error { return write(ctx, evt, "after") })
		}})
}

func probeSteps(ctx context.Context, t *testing.T, store *postgres.Store) (parts func(evt devent.Event) string) {
	t.Helper()
	onlyNewEvents(ctx, t, store)
	mustExec(ctx, t, store, `CREATE TABLE IF NOT EXISTS event_step_probe (event TEXT, part TEXT, UNIQUE (event, part))`)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DROP TABLE IF EXISTS event_step_probe`) })
	return func(evt devent.Event) string {
		return scalar[string](ctx, t, store, `SELECT COALESCE(string_agg(part, ', ' ORDER BY part), '') FROM event_step_probe WHERE event=$1`, evt.ID)
	}
}

func consumeWith(ctx context.Context, t *testing.T, store *postgres.Store, h *eventsteps.Handler, want devent.Event) {
	t.Helper()
	if got, err := store.ConsumeNext(ctx, nil, h.Handle); err != nil || got == nil || got.ID != want.ID {
		t.Fatalf("ConsumeNext = %v, %v; want %s", got, err, want.ID)
	}
}

func TestStepThatAlwaysFailsIsGivenUpAndCanBeStartedAgain(t *testing.T) {
	ctx, store := requireDatabase(t)
	parts := probeSteps(ctx, t, store)
	broken := true
	var seen []string
	h := steps(store, &seen, func(context.Context) error {
		if broken {
			return apperrors.Validation(`card "secret title" is closed`)
		}
		return nil
	})
	evt := assignment(ctx, t, store, id.NewID(), "always")
	consumeWith(ctx, t, store, h, evt)
	if got := parts(evt); got != "after, first" {
		t.Errorf("stored %q, want everything but the failed part", got)
	}
	if n, err := h.RetryDue(ctx, 20); n != 0 || err != nil {
		t.Errorf("tried %d parts before the pause was over, %v", n, err)
	}

	var pauses []string
	for range 7 {
		pauses = append(pauses, scalar[string](ctx, t, store, `SELECT round(extract(epoch FROM next_attempt_at-now())/60)::text FROM event_step_failures`))
		makeDue(ctx, t, store)
		if n, err := h.RetryDue(ctx, 20); n != 1 || err != nil {
			t.Fatalf("RetryDue = %d, %v; want one attempt", n, err)
		}
	}
	if got := strings.Join(pauses, " "); got != "1 4 16 64 256 360 360" {
		t.Errorf("pauses in minutes = %s", got)
	}
	if got := failures(ctx, t, store, evt); got != "probe second given_up 8" {
		t.Errorf("after the last attempt: %q", got)
	}
	if len(seen) != 8 {
		t.Errorf("reported %d failures, want 8", len(seen))
	}
	mustExec(ctx, t, store, `UPDATE event_step_failures SET next_attempt_at=now() - interval '1 day'`)
	if n, err := h.RetryDue(ctx, 20); n != 0 || err != nil {
		t.Errorf("tried a part that was given up: %d, %v", n, err)
	}

	repo := postgres.NewEventStepRepo(store)
	admin := eventsteps.NewService(repo, apppolicy.NewService(postgres.NewPolicyRepo(store)))
	as := func(identityID string) context.Context { return seededCtx(ctx, identityID, appctx.ActorHuman) }
	if _, err := admin.Overview(as(id.NewID()), seedTenantID); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Errorf("somebody without a role reads the failures: %v", err)
	}
	overview, err := admin.Overview(as(seedAdminID), seedTenantID)
	if err != nil || len(overview.MissingSchema) != 0 || len(overview.Failures) != 1 {
		t.Fatalf("overview = %+v, %v", overview, err)
	}
	if f := overview.Failures[0]; f.Step != "probe" || f.EventType != evt.Type || f.GivenUp != 1 || f.Retrying != 0 || f.LastError != "card …" {
		t.Errorf("failure = %+v", f)
	}

	broken = false
	if n, err := admin.Restart(as(seedAdminID), seedTenantID, "other", ""); n != 0 || err != nil {
		t.Errorf("restarting another step = %d, %v", n, err)
	}
	if n, err := admin.Restart(as(seedAdminID), seedTenantID, "probe", evt.Type); n != 1 || err != nil {
		t.Errorf("restart = %d, %v", n, err)
	}
	if n, err := h.RetryDue(ctx, 20); n != 1 || err != nil {
		t.Errorf("RetryDue after the restart = %d, %v", n, err)
	}
	if got, kept := parts(evt), failures(ctx, t, store, evt); got != "after, first, second, second again" || kept != "" {
		t.Errorf("in the end stored %q, kept %q", got, kept)
	}
}

// The worker stops, or loses its connection, during the attempt.
func TestStepWhileTheWorkerStops(t *testing.T) {
	ctx, store := requireDatabase(t)
	parts := probeSteps(ctx, t, store)
	mode := "stop"
	workerCtx, stop := context.WithCancel(ctx)
	defer stop()
	var seen []string
	h := steps(store, &seen, func(ctx context.Context) error {
		switch mode {
		case "stop":
			stop()
			return ctx.Err()
		case "fail":
			return errors.New("broken")
		case "lose the connection":
			_, err := store.Exec(ctx, `SELECT pg_terminate_backend(pg_backend_pid())`)
			return err
		}
		return nil
	})
	evt := assignment(ctx, t, store, id.NewID(), "stops")
	if _, err := store.ConsumeNext(workerCtx, nil, h.Handle); err == nil {
		t.Error("the event counts as handled although the worker stopped")
	}
	if got, kept := parts(evt), failures(ctx, t, store, evt); got != "" || kept != "" || len(seen) != 0 {
		t.Errorf("a stopped worker stored %q, kept %q and reported %q", got, kept, seen)
	}

	mode = "fail"
	consumeWith(ctx, t, store, h, evt)
	mode = "stop"
	workerCtx, stop = context.WithCancel(ctx)
	defer stop()
	makeDue(ctx, t, store)
	_, _ = h.RetryDue(workerCtx, 20)
	if got, kept := parts(evt), failures(ctx, t, store, evt); got != "after, first" || kept != "probe second retrying 1" {
		t.Errorf("after stopping during the retry: stored %q, kept %q", got, kept)
	}

	mode = "lose the connection"
	if _, err := h.RetryDue(ctx, 1); err != nil {
		t.Error(err)
	}
	if got, kept := parts(evt), failures(ctx, t, store, evt); got != "after, first" || kept != "probe second retrying 2" {
		t.Errorf("after losing the connection: stored %q, kept %q", got, kept)
	}

	mode = "work"
	makeDue(ctx, t, store)
	if n, err := h.RetryDue(ctx, 20); n != 1 || err != nil {
		t.Errorf("RetryDue = %d, %v", n, err)
	}
	if got, kept := parts(evt), failures(ctx, t, store, evt); got != "after, first, second, second again" || kept != "" {
		t.Errorf("in the end stored %q, kept %q", got, kept)
	}
}

// An event whose failure cannot be kept stays unhandled.
func TestEventStaysOpenWhenAFailureCannotBeKept(t *testing.T) {
	ctx, store := requireDatabase(t)
	parts := probeSteps(ctx, t, store)
	var seen []string
	h := steps(store, &seen, func(context.Context) error { return errors.New("broken") })
	accept := func() {
		_, _ = store.Exec(context.Background(), `ALTER TABLE event_step_failures DROP CONSTRAINT IF EXISTS refused`)
	}
	t.Cleanup(accept)
	mustExec(ctx, t, store, `ALTER TABLE event_step_failures ADD CONSTRAINT refused CHECK (step <> 'probe')`)
	evt := assignment(ctx, t, store, id.NewID(), "unkept")
	if _, err := store.ConsumeNext(ctx, nil, h.Handle); err == nil {
		t.Error("the event counts as handled")
	}
	if got := parts(evt); got != "" {
		t.Errorf("stored %q", got)
	}
	accept()
	consumeWith(ctx, t, store, h, evt)
}

// The usual path costs no statement more than the same writes without parts.
func TestPartsCostNoStatement(t *testing.T) {
	counter := &statementCounter{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(counter))
	probeSteps(ctx, t, store)
	var seen []string
	h := steps(store, &seen, func(context.Context) error { return nil })
	count := func(handle func(context.Context, devent.Event) error) int {
		assignment(ctx, t, store, id.NewID(), "count")
		counter.reset()
		if _, err := store.ConsumeNext(ctx, nil, handle); err != nil {
			t.Fatal(err)
		}
		return len(counter.snapshot())
	}
	with := count(h.Handle)
	without := count(func(ctx context.Context, evt devent.Event) error {
		for _, part := range []string{"1", "2", "3", "4"} {
			if _, err := store.Exec(ctx, `INSERT INTO event_step_probe (event, part) VALUES ($1,$2)`, evt.ID, part); err != nil {
				return err
			}
		}
		return nil
	})
	t.Logf("statements per event: %d with parts, %d without", with, without)
	if with != without {
		t.Errorf("statements = %d, want %d", with, without)
	}
}

// An agent that has acknowledged a later event still gets a late one.
func TestLateAgentEventIsNotSkipped(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo, subscription := postgres.NewAgentEventRepo(store), id.NewID()
	mustExec(ctx, t, store, `INSERT INTO agent_event_subscriptions (id, tenant_id, identity_id, name, event_types, cursor, status, created_at)
		VALUES ($1,$2,$3,'late','["task.assigned"]',0,'active',now()-interval '1 hour')`, subscription, seedTenantID, seedAgentID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM agent_event_subscriptions WHERE id=$1`, subscription)
	})
	seqOf := func(evt devent.Event) devent.Event {
		evt.Seq = scalar[int64](ctx, t, store, `UPDATE domain_events SET published_at=now() WHERE id=$1 RETURNING seq`, evt.ID)
		return evt
	}
	late := seqOf(assignment(ctx, t, store, id.NewID(), "late"))
	later := seqOf(assignment(ctx, t, store, id.NewID(), "later"))
	if _, err := repo.FanOut(ctx, later); err != nil {
		t.Fatal(err)
	}
	mustExec(ctx, t, store, `UPDATE agent_event_subscriptions SET cursor=$2 WHERE id=$1`, subscription, later.Seq)
	late.Late = true
	for range 2 { // repeating it changes nothing
		if _, err := repo.FanOut(ctx, late); err != nil {
			t.Fatal(err)
		}
	}
	if got := scalar[int64](ctx, t, store, `SELECT cursor FROM agent_event_subscriptions WHERE id=$1`, subscription); got != late.Seq-1 {
		t.Errorf("cursor = %d, want it before the late event %d", got, late.Seq)
	}
}

// With a column missing the worker does not start, and the server runs and says
// so until the column is there.
func TestMissingColumnIsReported(t *testing.T) {
	ctx, store := requireDatabase(t)
	repair := func() {
		_, _ = store.Exec(context.Background(), `ALTER TABLE event_step_failures RENAME COLUMN last_error_gone TO last_error`)
	}
	mustExec(ctx, t, store, `ALTER TABLE event_step_failures RENAME COLUMN last_error TO last_error_gone`)
	t.Cleanup(repair)

	worker := exec.CommandContext(ctx, buildWorker(ctx, t))
	worker.Env = append(os.Environ(), "DATABASE_URL="+databaseURL(t), "METRICS_ADDR=127.0.0.1:0", "STORAGE_GC_ENABLED=false")
	out, err := worker.CombinedOutput()
	if err == nil {
		t.Error("the worker ended without an error")
	}
	for _, want := range []string{"column event_step_failures.last_error", "run the migrations"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the worker's log lacks %q:\n%s", want, out)
		}
	}

	url, log := runServer(ctx, t, buildServer(ctx, t))
	if !strings.Contains(log.String(), "column event_step_failures.last_error") {
		t.Error("the server's log does not name the column")
	}
	call := func(method, path, token string, body any) (int, string) {
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, method, url+"/api/v1"+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		answer, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(answer)
	}
	if code, body := call("GET", "/health", "", nil); code != http.StatusOK || !strings.Contains(body, `"degraded"`) || !strings.Contains(body, `"version"`) {
		t.Errorf("health = %d %s, want 200, degraded and the version", code, body)
	}
	repair()
	if code, body := call("GET", "/health", "", nil); code != http.StatusOK || !strings.Contains(body, `"ok"`) {
		t.Errorf("health after the repair = %d %s", code, body)
	}
}
