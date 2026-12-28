package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
)

// workingAgent is an agent that sends requests to a running server.
type workingAgent struct {
	id, token, url string
	store          *postgres.Store
}

type agentAnswer struct {
	status int
	raw    string
	Data   struct {
		Execution struct{ ID string }
		Error     struct{ Code string }
	}
}

func newWorkingAgent(ctx context.Context, t *testing.T, store *postgres.Store, url string, limit int) workingAgent {
	t.Helper()
	a := workingAgent{id: id.NewID(), url: url, store: store}
	mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, username, display_name) VALUES ($1::uuid,$2,'agent','counter_'||$1::text,'Counter')`, a.id, seedTenantID)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM identities WHERE id=$1`, a.id) })
	mustExec(ctx, t, store, `INSERT INTO agent_profiles (id, tenant_id, provider, model, runtime, max_concurrent_tasks, max_concurrent_executions)
		VALUES ($1,$2,'test','test','test',$3,$3)`, a.id, seedTenantID, limit)
	mustExec(ctx, t, store, `INSERT INTO memberships (id, tenant_id, identity_id, resource_type, role_keys) VALUES ($1,$2,$3,'tenant','["tenant_admin"]')`, id.NewID(), seedTenantID, a.id)
	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: a.id, authx.ClaimTenant: seedTenantID, authx.ClaimType: "agent"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	a.token = token
	return a
}

func (a workingAgent) post(ctx context.Context, path, body string) (out agentAnswer, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.url+"/api/v1/agent/"+path, strings.NewReader(body))
	if err != nil {
		return out, err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &out)
	out.status, out.raw = resp.StatusCode, string(raw)
	return out, err
}

// onTask claims or releases a card at its current version.
func (a workingAgent) onTask(ctx context.Context, t *testing.T, action, task string) agentAnswer {
	t.Helper()
	version := scalar[int](ctx, t, a.store, `SELECT version FROM tasks WHERE id=$1`, task)
	out, err := a.post(ctx, "tasks/"+task+"/"+action, fmt.Sprintf(`{"expected_version":%d}`, version))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// work is the counter, the open executions and the cards with an open execution.
func (a workingAgent) work(ctx context.Context, t *testing.T) string {
	t.Helper()
	return scalar[string](ctx, t, a.store, `SELECT concat_ws(' ', p.active_tasks, count(e.id), count(DISTINCT e.task_id))
		FROM agent_profiles p LEFT JOIN agent_executions e ON e.agent_id=p.id AND e.status='running' WHERE p.id=$1 GROUP BY p.id`, a.id)
}

func TestAgentCountersFollowClaimsReleasesAndResults(t *testing.T) {
	ctx, store := requireDatabase(t)
	url := startServer(ctx, t)
	wantWork := func(t *testing.T, a workingAgent, want string) {
		t.Helper()
		if got := a.work(ctx, t); got != want {
			t.Errorf("counter, open executions, cards = %q, want %q", got, want)
		}
	}
	want := func(t *testing.T, got agentAnswer, status int, code string) agentAnswer {
		t.Helper()
		if got.status != status || got.Data.Error.Code != code {
			t.Errorf("answer = %d %s, want %d %q", got.status, got.raw, status, code)
		}
		return got
	}

	t.Run("release of a card that the agent does not hold", func(t *testing.T) {
		a := newWorkingAgent(ctx, t, store, url, 5)
		held, other := newPlace(ctx, t, store, seedTenantID).task, newPlace(ctx, t, store, seedTenantID).task
		want(t, a.onTask(ctx, t, "claim", held), 201, "")
		want(t, a.onTask(ctx, t, "release", other), 409, "conflict")
		wantWork(t, a, "1 1 1")
	})

	secondClaim := func(t *testing.T, limit int) {
		t.Helper()
		a := newWorkingAgent(ctx, t, store, url, limit)
		task := newPlace(ctx, t, store, seedTenantID).task
		first := want(t, a.onTask(ctx, t, "claim", task), 201, "")
		state := `SELECT concat_ws(' ', version, (SELECT count(*) FROM domain_events WHERE tenant_id=$2 AND (aggregate_id=$1::text OR payload->>'task_id'=$1::text))) FROM tasks WHERE id=$1::uuid`
		before := scalar[string](ctx, t, store, state, task, seedTenantID)
		second := want(t, a.onTask(ctx, t, "claim", task), 201, "")
		if second.Data.Execution.ID != first.Data.Execution.ID {
			t.Errorf("the second claim returned execution %q, want the running one %q", second.Data.Execution.ID, first.Data.Execution.ID)
		}
		if after := scalar[string](ctx, t, store, state, task, seedTenantID); after != before {
			t.Errorf("version and events = %q, want %q as before", after, before)
		}
		wantWork(t, a, "1 1 1")
	}
	t.Run("second claim", func(t *testing.T) { secondClaim(t, 5) })
	t.Run("second claim at the limit", func(t *testing.T) { secondClaim(t, 1) })

	t.Run("result for a finished execution", func(t *testing.T) {
		a := newWorkingAgent(ctx, t, store, url, 5)
		finished := newPlace(ctx, t, store, seedTenantID).task
		run := a.onTask(ctx, t, "claim", finished).Data.Execution.ID
		want(t, a.onTask(ctx, t, "claim", newPlace(ctx, t, store, seedTenantID).task), 201, "")
		for i, path := range []string{"/complete", "/fail", "/complete", "/progress"} {
			got, err := a.post(ctx, "executions/"+run+path, `{"error":"no","log":"more"}`)
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				want(t, got, 200, "")
			} else {
				want(t, got, 409, "conflict")
			}
		}
		if status := scalar[string](ctx, t, store, `SELECT status FROM agent_executions WHERE id=$1`, run); status != "completed" {
			t.Errorf("the execution became %q, want completed", status)
		}
		wantWork(t, a, "1 1 1")
		// The agent still holds the card, but its work was counted off already.
		want(t, a.onTask(ctx, t, "release", finished), 200, "")
		wantWork(t, a, "1 1 1")
	})

	t.Run("release", func(t *testing.T) {
		a := newWorkingAgent(ctx, t, store, url, 1)
		task := newPlace(ctx, t, store, seedTenantID).task
		run := want(t, a.onTask(ctx, t, "claim", task), 201, "").Data.Execution.ID
		want(t, a.onTask(ctx, t, "release", task), 200, "")
		wantWork(t, a, "0 0 0")
		if status := scalar[string](ctx, t, store, `SELECT status FROM agent_executions WHERE id=$1`, run); status != "cancelled" {
			t.Errorf("the execution became %q, want cancelled", status)
		}
		events := scalar[string](ctx, t, store, `SELECT COALESCE(string_agg(type || ' ' || actor_id || ' ' || payload::text, E'\n' ORDER BY seq), '') FROM domain_events
			WHERE tenant_id=$1 AND aggregate_id=$2 AND type <> 'task.claimed'`, seedTenantID, task)
		for _, part := range []string{"task.updated " + a.id, `["assignee_ids"]`, "task.released " + a.id, `{"agent_id": "` + a.id + `"}`} {
			if !strings.Contains(events, part) {
				t.Errorf("no %s in the events\n%s", part, events)
			}
		}
		want(t, a.onTask(ctx, t, "claim", task), 201, "") // the limit is free again
	})
}

func TestAgentCountersUnderParallelRequests(t *testing.T) {
	ctx, store := requireDatabase(t)
	const limit = 3
	url := startServer(ctx, t)
	agents := []workingAgent{newWorkingAgent(ctx, t, store, url, limit), newWorkingAgent(ctx, t, store, url, limit)}
	tasks := make([]string, limit+1)
	for i := range tasks {
		tasks[i] = newPlace(ctx, t, store, seedTenantID).task
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := map[string]int{}
	for worker := range 12 {
		a := agents[worker%2]
		wg.Go(func() {
			for range 40 {
				task := tasks[rand.IntN(len(tasks))]
				rows, err := store.Query(ctx, `SELECT version, (SELECT id::text FROM agent_executions WHERE agent_id=$2 AND task_id=$1 ORDER BY created_at DESC LIMIT 1)
					FROM tasks WHERE id=$1`, task, a.id)
				if err != nil {
					t.Error(err)
					return
				}
				card, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[struct {
					Version int
					Run     *string
				}])
				if err != nil {
					t.Error(err)
					return
				}
				action := []string{"claim", "claim", "release", "complete", "fail"}[rand.IntN(5)]
				path, body := "tasks/"+task+"/"+action, fmt.Sprintf(`{"expected_version":%d}`, card.Version)
				if action == "complete" || action == "fail" {
					if card.Run == nil {
						continue
					}
					path, body = "executions/"+*card.Run+"/"+action, `{"error":"no"}`
				}
				got, err := a.post(ctx, path, body)
				if err != nil || got.status >= 300 && got.status != http.StatusConflict {
					t.Errorf("%s = %d %s %v", path, got.status, got.raw, err)
				}
				if got.status < 300 {
					mu.Lock()
					done[action]++
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	t.Logf("accepted: %v", done)
	for _, action := range []string{"claim", "release", "complete", "fail"} {
		if done[action] == 0 {
			t.Errorf("no %s was accepted, the test proves nothing about it", action)
		}
	}
	for _, a := range agents {
		var counter, open, cards int
		if _, err := fmt.Sscan(a.work(ctx, t), &counter, &open, &cards); err != nil {
			t.Fatal(err)
		}
		if counter != open || open != cards || counter > limit {
			t.Errorf("counter %d, open executions %d, cards %d; want them equal and at most %d", counter, open, cards, limit)
		}
		if lost := scalar[int](ctx, t, store, `SELECT count(*) FROM agent_executions e JOIN tasks t ON t.id=e.task_id
			WHERE e.agent_id=$1 AND e.status='running' AND NOT t.assignee_ids ? $1::text`, a.id); lost != 0 {
			t.Errorf("%d open executions for cards that the agent does not hold", lost)
		}
	}
}

func TestMigrationCorrectsAgentCounters(t *testing.T) {
	ctx, store := requireDatabase(t)
	migration, err := os.ReadFile("../../migrations/000059_agent_work_counters.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	a := newWorkingAgent(ctx, t, store, "", 9)
	idle := newWorkingAgent(ctx, t, store, "", 9)
	held, released := newPlace(ctx, t, store, seedTenantID).task, newPlace(ctx, t, store, seedTenantID).task
	mustExec(ctx, t, store, `UPDATE tasks SET assignee_ids=jsonb_build_array($2::text) WHERE id=$1`, held, a.id)
	add := func(task any, status string, minute int) string {
		t.Helper()
		run := id.NewID()
		mustExec(ctx, t, store, `INSERT INTO agent_executions (id, tenant_id, agent_id, task_id, status, created_at)
			VALUES ($1,$2,$3,$4,$5,'2026-01-01'::timestamptz + make_interval(mins => $6))`, run, seedTenantID, a.id, task, status, minute)
		return run
	}
	want := map[string]string{
		add(held, "running", 1):     "cancelled",
		add(held, "running", 2):     "running",
		add(held, "completed", 3):   "completed",
		add(released, "running", 4): "cancelled",
		add(released, "failed", 5):  "failed",
		add(nil, "running", 6):      "cancelled",
	}
	mustExec(ctx, t, store, `UPDATE agent_profiles SET active_tasks=7 WHERE id IN ($1,$2)`, a.id, idle.id)
	for range 2 {
		mustExec(ctx, t, store, string(migration))
		for run, status := range want {
			if got := scalar[string](ctx, t, store, `SELECT concat_ws(' ', status, (finished_at IS NOT NULL)::text) FROM agent_executions WHERE id=$1`, run); got != fmt.Sprintf("%s %t", status, status == "cancelled") {
				t.Errorf("execution = %q, want %s", got, status)
			}
		}
		if got := a.work(ctx, t) + ", " + idle.work(ctx, t); got != "1 1 1, 0 0 0" {
			t.Errorf("counter, open executions, cards = %q", got)
		}
	}
}
