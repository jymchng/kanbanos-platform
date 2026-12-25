package integration

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
)

// startLoopWorker builds and runs the real worker binary, so these tests cover
// the production path: outbox, automation service, worker executor, task
// service, publisher and outbox again.
func startLoopWorker(ctx context.Context, t *testing.T) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "worker")
	build := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/worker")
	build.Dir = filepath.Join("..", "..")
	build.Env = withGoPath(os.Environ())
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/worker: %v\n%s", err, out)
	}
	var log strings.Builder
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(os.Environ(), "DATABASE_URL="+databaseURL(t),
		"WORKER_POLL_INTERVAL=100ms", "METRICS_ADDR=127.0.0.1:0", "STORAGE_GC_ENABLED=false")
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
}

// loopRule stores an enabled rule that applies transition whenever a card
// enters state. maxRuns bounds the test should loop protection not work.
func loopRule(ctx context.Context, t *testing.T, store *postgres.Store, name, state, transition string, maxRuns int) (ruleID, key string) {
	t.Helper()
	ruleID = id.NewID()
	key = name + "-" + ruleID
	mustExec(ctx, t, store, `
		INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, conditions, actions, execution_policy, created_by)
		VALUES ($1,$2,$3,$3,'{"type":"workflow_transition"}',
			jsonb_build_array(jsonb_build_object('type','field','field','to_state','op','equals','value',$4::text)),
			jsonb_build_array(jsonb_build_object('type','change_status','config',jsonb_build_object('transition_key',$5::text))),
			jsonb_build_object('max_runs_per_hour',$6::int), $7)`,
		ruleID, seedTenantID, key, state, transition, maxRuns, seedHumanID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, ruleID)
	})
	return ruleID, key
}

// enterState publishes the event of a person moving the card into state.
func enterState(ctx context.Context, t *testing.T, store *postgres.Store, taskID, state string, extra map[string]any) {
	t.Helper()
	mustExec(ctx, t, store, `UPDATE tasks SET state_key=$2 WHERE id=$1`, taskID, state)
	mustExec(ctx, t, store, `
		INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state)
		VALUES ($1,$2,'software_dev',1,$3,$4)`, id.NewID(), seedTenantID, taskID, state)
	payload := map[string]any{"to_state": state}
	for k, v := range extra {
		payload[k] = v
	}
	raw, _ := json.Marshal(payload)
	evt := devent.New(seedTenantID, devent.TypeTaskTransitioned, "task", taskID, "human", seedHumanID, raw)
	if err := postgres.NewOutboxPublisher(store).Publish(ctx, evt); err != nil {
		t.Fatalf("publish: %v", err)
	}
}

// settle waits until the card's events are all consumed and none is added.
func settle(ctx context.Context, t *testing.T, store *postgres.Store, taskID string) {
	t.Helper()
	waitFor(t, 60*time.Second, "the card's events to be consumed", func() bool {
		return scalar[bool](ctx, t, store,
			`SELECT NOT EXISTS (SELECT 1 FROM domain_events WHERE aggregate_id=$1 AND published_at IS NULL)`, taskID)
	})
}

func countRuns(ctx context.Context, t *testing.T, store *postgres.Store, status string, ruleIDs ...string) int {
	t.Helper()
	return scalar[int](ctx, t, store,
		`SELECT count(*)::int FROM automation_runs WHERE automation_id=ANY($1::uuid[]) AND status=$2`, ruleIDs, status)
}

func TestAutomationLoopStopsThroughTheOutbox(t *testing.T) {
	ctx, store := requireDatabase(t)
	_, tasks := fixtureBoard(t, ctx, store, 3)
	startLoopWorker(ctx, t)

	t.Run("two rules that undo each other", func(t *testing.T) {
		const safetyCap = 15 // per rule; only reached without loop protection
		block, blockKey := loopRule(ctx, t, store, "block", "implementation", "block", safetyCap)
		unblock, unblockKey := loopRule(ctx, t, store, "unblock", "blocked", "unblock", safetyCap)
		enterState(ctx, t, store, tasks[0], "implementation", nil)
		settle(ctx, t, store, tasks[0])

		if got := countRuns(ctx, t, store, "completed", block, unblock); got != 5 {
			t.Errorf("completed runs = %d, want 5 (the documented limit)", got)
		}
		if got := countRuns(ctx, t, store, "failed", block, unblock); got != 1 {
			t.Fatalf("stopped runs = %d, want 1", got)
		}
		reason := scalar[string](ctx, t, store,
			`SELECT error FROM automation_runs WHERE automation_id=$1 AND status='failed'`, unblock)
		for _, want := range []string{"loop protection", blockKey, unblockKey} {
			if !strings.Contains(reason, want) {
				t.Errorf("reason %q does not name %q", reason, want)
			}
		}
	})

	t.Run("a chain of two rules completes", func(t *testing.T) {
		start, _ := loopRule(ctx, t, store, "start", "ready", "start_impl", 15)
		block, _ := loopRule(ctx, t, store, "then-block", "implementation", "block", 15)
		enterState(ctx, t, store, tasks[1], "ready", nil)
		settle(ctx, t, store, tasks[1])
		if got := countRuns(ctx, t, store, "completed", start, block); got != 2 {
			t.Errorf("completed runs = %d, want 2", got)
		}
		if got := countRuns(ctx, t, store, "failed", start, block); got != 0 {
			t.Errorf("failed runs = %d, want 0", got)
		}
	})

	t.Run("a forged marker is dropped", func(t *testing.T) {
		rule, key := loopRule(ctx, t, store, "guarded", "ready", "start_impl", 15)
		enterState(ctx, t, store, tasks[2], "ready", map[string]any{
			"_automation": key, "_automation_root": key, "_automation_depth": 99})
		settle(ctx, t, store, tasks[2])
		if got := countRuns(ctx, t, store, "completed", rule); got != 1 {
			t.Errorf("completed runs = %d, want 1: a forged marker suppressed the rule", got)
		}
	})
}
