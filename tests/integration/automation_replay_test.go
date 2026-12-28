package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
)

// startServer builds and runs the real server binary and returns its URL, so
// the test covers the executor the API process is wired with.
func startServer(ctx context.Context, t *testing.T) string {
	t.Helper()
	url, _ := runServer(ctx, t, buildServer(ctx, t))
	return url
}

func buildServer(ctx context.Context, t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "server")
	build := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/server")
	build.Dir = filepath.Join("..", "..")
	build.Env = withGoPath(os.Environ())
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/server: %v\n%s", err, out)
	}
	return bin
}

// serverLog collects the output of a running server.
type serverLog struct {
	mu  sync.Mutex
	out strings.Builder
}

func (l *serverLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.out.Write(p)
}

func (l *serverLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.out.String()
}

func serverCommand(ctx context.Context, t *testing.T, bin, addr string) (*exec.Cmd, *serverLog) {
	t.Helper()
	log := &serverLog{}
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(os.Environ(), "DATABASE_URL="+databaseURL(t), "AUTH_SECRET="+authSecret,
		"HTTP_ADDR="+addr, "METRICS_ADDR=127.0.0.1:0", "STORAGE_LOCAL_DIR="+t.TempDir())
	cmd.Stdout, cmd.Stderr = log, log
	return cmd, log
}

func runServer(ctx context.Context, t *testing.T, bin string) (string, *serverLog) {
	t.Helper()
	addr := freeAddr(t)
	cmd, log := serverCommand(ctx, t, bin, addr)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("server log:\n%s", log.String())
		}
	})
	waitFor(t, 30*time.Second, "the server to listen", func() bool {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	})
	return "http://" + addr, log
}

func freeAddr(t *testing.T) string {
	t.Helper()
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer probe.Close()
	return probe.Addr().String()
}

type childRun struct {
	Status  string `json:"status"`
	Error   string `json:"error"`
	Actions []struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	} `json:"action_results"`
}

// TestAutomationRetryAndReplayActLikeTheWorker runs a rule in the worker, then
// retries and replays it through the API and compares what happened to the card.
func TestAutomationRetryAndReplayActLikeTheWorker(t *testing.T) {
	ctx, store := requireDatabase(t)
	const bob = "a1000000-0000-4000-8000-000000000002" // member: transition, but not configure
	url := startServer(ctx, t)
	startLoopWorker(ctx, t)

	// An identity that may configure rules, but may not touch cards.
	configurer, role := id.NewID(), "rule_admin_"+id.NewID()[:8]
	mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, username, display_name, status, created_at, updated_at)
		VALUES ($1, $2, 'human', $3, 'Rule admin', 'active', now(), now())`, configurer, seedTenantID, role)
	mustExec(ctx, t, store, `INSERT INTO roles (id, tenant_id, key, name, description, permissions, is_system, created_at)
		VALUES ($1, $2, $3, $3, '', '["view","configure"]', FALSE, now())`, id.NewID(), seedTenantID, role)
	mustExec(ctx, t, store, `INSERT INTO memberships (id, tenant_id, identity_id, resource_type, role_keys, created_at)
		VALUES ($1, $2, $3, 'tenant', jsonb_build_array($4::text), now())`, id.NewID(), seedTenantID, configurer, role)
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Exec(c, `DELETE FROM memberships WHERE identity_id=$1`, configurer)
		_, _ = store.Exec(c, `DELETE FROM roles WHERE key=$1`, role)
		_, _ = store.Exec(c, `DELETE FROM identities WHERE id=$1`, configurer)
	})

	// newRule stores a rule for cards entering "ready".
	newRule := func(t *testing.T, actions string) string {
		t.Helper()
		ruleID := id.NewID()
		mustExec(ctx, t, store, `INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, conditions, actions, execution_policy, created_by)
			VALUES ($1,$2,$3,$3,'{"type":"workflow_transition"}',
				'[{"type":"field","field":"to_state","op":"equals","value":"ready"}]', $4::jsonb, '{}', $5)`,
			ruleID, seedTenantID, "replay-"+ruleID, actions, seedHumanID)
		t.Cleanup(func() {
			_, _ = store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, ruleID)
		})
		return ruleID
	}
	// newCard returns a card in "ready" whose events the rule has not seen.
	newCard := func(t *testing.T) string {
		t.Helper()
		_, tasks := fixtureBoard(t, ctx, store, 1)
		mustExec(ctx, t, store, `UPDATE tasks SET state_key='ready' WHERE id=$1`, tasks[0])
		mustExec(ctx, t, store, `INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state)
			VALUES ($1,$2,'software_dev',1,$3,'ready')`, id.NewID(), seedTenantID, tasks[0])
		return tasks[0]
	}
	// failedRun stores a finished run whose first n actions all failed.
	failedRun := func(t *testing.T, ruleID, taskID string, n int) string {
		t.Helper()
		runID := id.NewID()
		mustExec(ctx, t, store, `INSERT INTO automation_runs (id, tenant_id, automation_id, trigger_event, trigger_type, status, task_id, action_results, actor_id, finished_at)
			SELECT $1,$2,id,'task.transitioned','workflow_transition','failed',$4,
				(SELECT jsonb_agg(jsonb_build_object('index', a.n - 1, 'action_type', a.action->>'type', 'status', 'failed', 'started_at', now()))
				 FROM jsonb_array_elements(actions) WITH ORDINALITY AS a(action, n) WHERE a.n <= $5), $6, now()
			FROM automation_definitions WHERE id=$3`,
			runID, seedTenantID, ruleID, taskID, n, seedHumanID)
		return runID
	}
	call := func(t *testing.T, who, ruleID, runID, operation string) (int, childRun) {
		t.Helper()
		token, err := authx.IssueToken([]byte(authSecret), map[string]any{
			authx.ClaimSub: who, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			fmt.Sprintf("%s/api/v1/automations/%s/runs/%s/%s", url, ruleID, runID, operation), strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out struct {
			Data childRun `json:"data"`
		}
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out.Data
	}
	// effect is everything the rule should change on a card.
	effect := func(t *testing.T, taskID string) string {
		t.Helper()
		return scalar[string](ctx, t, store, `SELECT state_key || ' history=' ||
			(SELECT count(*) FROM workflow_transition_history WHERE task_id=t.id) || ' comments=' ||
			(SELECT coalesce(string_agg(author_type || ':' || regexp_replace(body, '^\[[^]]*\] ', ''), ','), '') FROM task_comments WHERE task_id=t.id)
			FROM tasks t WHERE id=$1`, taskID)
	}

	const actions = `[{"type":"change_status","config":{"transition_key":"start_impl"}},
		{"type":"create_comment","config":{"body":"Work started"}}]`
	rule := newRule(t, actions)
	original := newCard(t)
	evt := devent.New(seedTenantID, devent.TypeTaskTransitioned, "task", original, "human", seedHumanID, json.RawMessage(`{"to_state":"ready"}`))
	if err := postgres.NewOutboxPublisher(store).Publish(ctx, evt); err != nil {
		t.Fatal(err)
	}
	settle(ctx, t, store, original)
	want := effect(t, original)
	if want != "implementation history=1 comments=system:Work started" {
		t.Fatalf("the worker's own run did: %s", want)
	}

	for _, operation := range []string{"retry", "replay?dry_run=false"} {
		t.Run(operation, func(t *testing.T) {
			card := newCard(t)
			code, run := call(t, seedHumanID, rule, failedRun(t, rule, card, 2), operation)
			if code != http.StatusOK && code != http.StatusCreated || run.Status != "completed" {
				t.Fatalf("%s = %d %+v", operation, code, run)
			}
			if got := effect(t, card); got != want {
				t.Errorf("run reported %q, but the card is %q, want %q as in the worker", run.Status, got, want)
			}
		})
	}

	t.Run("dry run changes nothing", func(t *testing.T) {
		card := newCard(t)
		before := effect(t, card)
		if _, run := call(t, seedHumanID, rule, failedRun(t, rule, card, 2), "replay"); run.Status != "dry_run" {
			t.Errorf("run = %+v, want a dry run", run)
		}
		if got := effect(t, card); got != before {
			t.Errorf("card = %q, want %q", got, before)
		}
	})

	t.Run("actions that cannot act fail", func(t *testing.T) {
		broken := newRule(t, `[{"type":"assign_user","config":{"user_id":"x"}},{"type":"create_comment","config":{}},{"type":"add_tag"}]`)
		card := newCard(t)
		_, run := call(t, seedHumanID, broken, failedRun(t, broken, card, 3), "retry")
		if run.Status != "failed" || len(run.Actions) != 3 {
			t.Fatalf("run = %+v, want failed with three results", run)
		}
		for i, reason := range []string{"assign_user", "body", "tag_key"} {
			if run.Actions[i].Status != "failed" || !strings.Contains(run.Actions[i].Error, reason) {
				t.Errorf("action %d = %+v, want a failure naming %q", i, run.Actions[i], reason)
			}
		}
	})

	t.Run("add_tag on a card that has the tag", func(t *testing.T) {
		tag := "replay-" + id.NewID()[:8]
		mustExec(ctx, t, store, `INSERT INTO tags (id, tenant_id, key, name) VALUES ($1,$2,$3,$3)`, id.NewID(), seedTenantID, tag)
		t.Cleanup(func() {
			_, _ = store.Exec(context.Background(), `DELETE FROM tag_bindings WHERE tag_key=$1`, tag)
			_, _ = store.Exec(context.Background(), `DELETE FROM tags WHERE key=$1`, tag)
		})
		tagger, card := newRule(t, `[{"type":"add_tag","config":{"tag_key":"`+tag+`"}}]`), newCard(t)
		mustExec(ctx, t, store, `INSERT INTO tag_bindings (id, tenant_id, tag_key, target_type, target_id, created_by) VALUES ($1,$2,$3,'task',$4,$5)`,
			id.NewID(), seedTenantID, tag, card, seedHumanID)
		runID := failedRun(t, tagger, card, 1)
		for _, operation := range []string{"retry", "replay?dry_run=false"} {
			if _, run := call(t, seedHumanID, tagger, runID, operation); run.Status != "completed" {
				t.Errorf("%s = %+v, want completed", operation, run)
			}
		}
		// And in the worker.
		evt := devent.New(seedTenantID, devent.TypeTaskTransitioned, "task", card, "human", seedHumanID, json.RawMessage(`{"to_state":"ready"}`))
		if err := postgres.NewOutboxPublisher(store).Publish(ctx, evt); err != nil {
			t.Fatal(err)
		}
		settle(ctx, t, store, card)
		if got := countRuns(ctx, t, store, "completed", tagger); got != 3 {
			t.Errorf("completed runs = %d, want 3", got)
		}
		if got := scalar[int](ctx, t, store, `SELECT count(*)::int FROM tag_bindings WHERE target_id=$1`, card); got != 1 {
			t.Errorf("tag bindings = %d, want 1", got)
		}
	})

	t.Run("permissions", func(t *testing.T) {
		card := newCard(t)
		before, runID := effect(t, card), failedRun(t, rule, card, 2)
		for _, operation := range []string{"retry", "replay?dry_run=false"} {
			if code, _ := call(t, bob, rule, runID, operation); code != http.StatusForbidden {
				t.Errorf("%s without configure = %d, want 403", operation, code)
			}
			// Configuring rules gives no right to the card itself.
			_, run := call(t, configurer, rule, runID, operation)
			if run.Status != "failed" || !strings.Contains(run.Error, "forbidden") {
				t.Errorf("%s by a caller without card permissions = %+v, want a forbidden failure", operation, run)
			}
		}
		if got := effect(t, card); got != before {
			t.Errorf("card = %q, want %q", got, before)
		}
	})

	t.Run("a replay stays inside the loop limit", func(t *testing.T) {
		const safetyCap = 15
		block, _ := loopRule(ctx, t, store, "replay-block", "implementation", "block", safetyCap)
		unblock, _ := loopRule(ctx, t, store, "replay-unblock", "blocked", "unblock", safetyCap)
		card := newCard(t)
		mustExec(ctx, t, store, `UPDATE tasks SET state_key='implementation' WHERE id=$1`, card)
		mustExec(ctx, t, store, `UPDATE workflow_instances SET current_state='implementation' WHERE task_id=$1`, card)
		runID := failedRun(t, block, card, 1)
		if _, run := call(t, seedHumanID, block, runID, "replay?dry_run=false"); run.Status != "completed" {
			t.Fatalf("replay = %+v", run)
		}
		settle(ctx, t, store, card)
		if got := countRuns(ctx, t, store, "completed", block, unblock); got != 5 {
			t.Errorf("completed runs = %d, want 5 including the replay", got)
		}
		if got := scalar[int](ctx, t, store, `SELECT count(*)::int FROM automation_runs
			WHERE automation_id=ANY($1::uuid[]) AND error LIKE 'loop protection:%'`, []string{block, unblock}); got != 1 {
			t.Errorf("stopped runs = %d, want 1", got)
		}
	})
}
