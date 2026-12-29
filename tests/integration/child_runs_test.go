package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	apptag "github.com/kanbanos/platform/internal/application/tag"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

type executorFunc func(ctx context.Context) error

func (f executorFunc) Execute(ctx context.Context, _ *dautomation.Definition, _ dautomation.Action, _ devent.Event) error {
	return f(ctx)
}

func automationService(store *postgres.Store, act executorFunc) *appautomation.Service {
	return appautomation.NewService(postgres.NewAutomationRepo(store), policytest.AllowAll{}, act)
}

// staleRun returns the failed run of a stale rule on one card that has been in
// its state for a day.
func staleRun(ctx context.Context, t *testing.T, store *postgres.Store) (ruleID, runID string) {
	t.Helper()
	board, tasks := fixtureBoard(t, ctx, store, 1)
	mustExec(ctx, t, store, `INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state, entered_at)
		VALUES ($1,$2,'software_dev',1,$3,'ready',now() - interval '1 day')`, id.NewID(), seedTenantID, tasks[0])
	mustExec(ctx, t, store, `UPDATE tasks SET state_key='ready' WHERE id=$1`, tasks[0])
	ruleID = id.NewID()
	mustExec(ctx, t, store, `INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, conditions, actions, execution_policy, created_by)
		VALUES ($1,$2,$3,$3,jsonb_build_object('type','task_stale','config',jsonb_build_object('threshold','1h','board_id',$4::text,'state_keys',jsonb_build_array('ready'))),
			'[]','[{"type":"add_tag","config":{"tag_key":"old"}}]','{}',$5)`, ruleID, seedTenantID, "stale-"+ruleID, board, seedHumanID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, ruleID)
	})
	scanStale(ctx, t, automationService(store, func(context.Context) error { return errors.New("storage down") }))
	return ruleID, scalar[string](ctx, t, store, `SELECT id::text FROM automation_runs WHERE automation_id=$1 AND status='failed'`, ruleID)
}

func scanStale(ctx context.Context, t *testing.T, svc *appautomation.Service) {
	t.Helper()
	if _, err := svc.ScanStale(ctx, time.Now()); err != nil {
		t.Fatalf("scan: %v", err)
	}
}

func TestStaleRunCanBeRetriedAndReplayed(t *testing.T) {
	ctx, store := requireDatabase(t)
	rule, run := staleRun(ctx, t, store)
	acted := 0
	svc := automationService(store, func(context.Context) error { acted++; return nil })
	if _, err := svc.RetryRun(ctx, seedTenantID, rule, run); err != nil {
		t.Errorf("retry: %v", err)
	}
	for range 2 {
		if _, err := svc.ReplayRun(ctx, seedTenantID, rule, run, false); err != nil {
			t.Errorf("replay: %v", err)
		}
	}
	if acted != 3 {
		t.Errorf("actions = %d, want 3", acted)
	}
	scanStale(ctx, t, svc)
	if acted != 3 {
		t.Error("a second scan of the same stale period ran the rule again")
	}
}

// The down migration must work, and lose nothing, when such retries exist.
func TestStaleRetriesSurviveMigration50(t *testing.T) {
	ctx, store := requireDatabase(t)
	rule, run := staleRun(ctx, t, store)
	svc := automationService(store, func(context.Context) error { return nil })
	if _, err := svc.RetryRun(ctx, seedTenantID, rule, run); err != nil {
		t.Fatalf("retry: %v", err)
	}
	conn, err := pgx.Connect(ctx, databaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	tx, err := conn.Begin(ctx) // never committed: other tests keep the schema
	if err != nil {
		t.Fatal(err)
	}
	history := func() (out string) {
		t.Helper()
		if err := tx.QueryRow(ctx, `SELECT string_agg(kind || ' ' || split_part(trigger_event, ':', 1), ', ' ORDER BY started_at)
			FROM automation_runs WHERE automation_id=$1`, rule).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, step := range []struct{ direction, want string }{
		{"down", "run task.stale, retry retry-of"},
		{"up", "run task.stale, retry task.stale"},
	} {
		sql, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000050_stale_once_allows_retry."+step.direction+".sql"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.PgConn().Exec(ctx, string(sql)).ReadAll(); err != nil {
			t.Fatalf("%s: %v", step.direction, err)
		}
		if got := history(); got != step.want {
			t.Errorf("after %s: runs = %q, want %q", step.direction, got, step.want)
		}
	}
}

func TestDisconnectedCallerLeavesNoRunningRun(t *testing.T) {
	ctx, store := requireDatabase(t)
	rule, run := staleRun(ctx, t, store)
	request, disconnect := context.WithCancel(ctx)
	defer disconnect()
	gone := automationService(store, func(ctx context.Context) error { disconnect(); return ctx.Err() })
	_, _ = gone.ReplayRun(request, seedTenantID, rule, run, false)
	if n := countRuns(ctx, t, store, "running", rule); n != 0 {
		t.Errorf("runs left in running = %d, want 0", n)
	}
	// Only the stale run itself failed because of the rule.
	if n := scalar[int](ctx, t, store, `SELECT consecutive_failures FROM automation_alert_state WHERE automation_id=$1`, rule); n != 1 {
		t.Errorf("failures counted for the rule's alert = %d, want 1", n)
	}
	svc := automationService(store, func(context.Context) error { return nil })
	if _, err := svc.RetryRun(ctx, seedTenantID, rule, run); err != nil {
		t.Errorf("retry after the disconnect: %v", err)
	}
	// Nothing starts, and nothing counts as run, once the caller is gone.
	before := countRuns(ctx, t, store, "failed", rule)
	_, _ = gone.ReplayRun(request, seedTenantID, rule, run, false)
	if n := countRuns(ctx, t, store, "failed", rule); n != before {
		t.Errorf("failed runs = %d, want %d", n, before)
	}
}

// A killed process leaves its retry in "running", which blocks the others.
func TestAbandonedRetryStopsBlocking(t *testing.T) {
	ctx, store := requireDatabase(t)
	rule, run := staleRun(ctx, t, store)
	child := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO automation_runs (id, tenant_id, automation_id, trigger_event, trigger_type, status, kind, origin_run_id, started_at)
		VALUES ($1,$2,$3,'task.stale','task_stale','running','retry',$4,now() - interval '50 minutes')`, child, seedTenantID, rule, run)
	svc := automationService(store, func(context.Context) error { return nil })
	if _, err := svc.RetryRun(ctx, seedTenantID, rule, run); !apperrors.Is(err, apperrors.CodeConflict) {
		t.Errorf("retry beside a running one: err = %v, want a conflict", err)
	}
	mustExec(ctx, t, store, `UPDATE automation_runs SET started_at = now() - interval '61 minutes' WHERE id=$1`, child)
	if _, err := svc.RetryRun(ctx, seedTenantID, rule, run); err != nil {
		t.Errorf("retry after an abandoned one: %v", err)
	}
	if got := scalar[string](ctx, t, store, `SELECT status FROM automation_runs WHERE id=$1 AND finished_at IS NOT NULL`, child); got != "failed" {
		t.Errorf("abandoned retry = %q, want failed", got)
	}
}

func TestRemoveTagNeedsAnExistingTag(t *testing.T) {
	ctx, store := requireDatabase(t)
	_, tasks := fixtureBoard(t, ctx, store, 1)
	tag := "gone_" + strings.ReplaceAll(id.NewID(), "-", "")
	mustExec(ctx, t, store, `INSERT INTO tags (id, tenant_id, key, name, created_at) VALUES ($1,$2,$3,$3,now())`, id.NewID(), seedTenantID, tag)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM tags WHERE tenant_id=$1 AND key=$2`, seedTenantID, tag)
	})
	exec := appautomation.NewExecutor(nil, apptag.NewService(postgres.NewTagRepo(store), policytest.AllowAll{}, cardService(store, policytest.AllowAll{})), nil, nil, nil, nil)
	remove := func(key string) error {
		return exec.Execute(ctx, &dautomation.Definition{}, dautomation.Action{Type: dautomation.ActionRemoveTag,
			Config: json.RawMessage(`{"tag_key":"` + key + `"}`)}, devent.Event{TenantID: seedTenantID, AggregateType: "task", AggregateID: tasks[0]})
	}
	if err := remove(tag); err != nil {
		t.Errorf("a tag the card does not have: %v", err)
	}
	if err := remove(tag + "_typo"); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("a tag that does not exist: err = %v, want not found", err)
	}
}

// TestReplayOfAReplay uses the real server, and so the real executor.
func TestReplayOfAReplay(t *testing.T) {
	ctx, store := requireDatabase(t)
	url := startServer(ctx, t)
	_, tasks := fixtureBoard(t, ctx, store, 1)
	const tag = "child-runs"
	mustExec(ctx, t, store, `INSERT INTO tags (id, tenant_id, key, name, created_at) VALUES ($1,$2,$3,$3,now()) ON CONFLICT DO NOTHING`, id.NewID(), seedTenantID, tag)
	mustExec(ctx, t, store, `UPDATE tasks SET tags=jsonb_build_array($2::text) WHERE id=$1`, tasks[0], tag)
	rule, first := id.NewID(), id.NewID()
	mustExec(ctx, t, store, `INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, conditions, actions, execution_policy, created_by)
		VALUES ($1,$2,$3,$3,'{"type":"task_assigned"}','[]',jsonb_build_array(
			jsonb_build_object('type','create_comment','config',jsonb_build_object('body','Look at this')),
			jsonb_build_object('type','remove_tag','config',jsonb_build_object('tag_key',$4::text))),'{}',$5)`,
		rule, seedTenantID, "again-"+rule, tag, seedHumanID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, rule)
		_, _ = store.Exec(context.Background(), `DELETE FROM tags WHERE tenant_id=$1 AND key=$2`, seedTenantID, tag)
	})
	mustExec(ctx, t, store, `INSERT INTO automation_runs (id, tenant_id, automation_id, trigger_event, trigger_type, status, task_id, actor_id, finished_at)
		VALUES ($1,$2,$3,'task.assigned','task_assigned','completed',$4,$5,now())`, first, seedTenantID, rule, tasks[0], seedHumanID)
	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: seedHumanID, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	run := first
	for i := range 3 {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			fmt.Sprintf("%s/api/v1/automations/%s/runs/%s/replay?dry_run=false", url, rule, run), strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var out struct {
			Data dautomation.Run `json:"data"`
		}
		if err := json.Unmarshal(raw, &out); err != nil || out.Data.ID == "" {
			t.Fatalf("replay %d: %d %s", i+1, resp.StatusCode, raw)
		}
		if out.Data.Status != "completed" {
			t.Errorf("replay %d = %s: %s", i+1, out.Data.Status, out.Data.Error)
		}
		if out.Data.OriginRunID != first {
			t.Errorf("replay %d has origin %s, want the first run %s", i+1, out.Data.OriginRunID, first)
		}
		run = out.Data.ID
	}
	if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM task_comments WHERE task_id=$1`, tasks[0]); n != 1 {
		t.Errorf("comments = %d, want 1", n)
	}
	if tags := scalar[string](ctx, t, store, `SELECT tags::text FROM tasks WHERE id=$1`, tasks[0]); tags != "[]" {
		t.Errorf("tags = %s, want the tag removed", tags)
	}
}
