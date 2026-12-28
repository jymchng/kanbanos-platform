package integration

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

func sendAs(ctx context.Context, token, url, method, path, body string) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, method, url+"/api/v1"+path, strings.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw), err
}

// Whatever ends an agent's work on a card ends its execution too, and only its.
func TestTakingAnAgentOffACardEndsItsExecution(t *testing.T) {
	ctx, store := requireDatabase(t)
	url := startServer(ctx, t)
	token := adminToken(t, nil)
	repo := postgres.NewTaskRepo(store)
	send := func(t *testing.T, method, path, body string) {
		t.Helper()
		if status, raw, err := sendAs(ctx, token, url, method, path, body); err != nil || status != http.StatusOK {
			t.Fatalf("%s %s = %d %s %v", method, path, status, raw, err)
		}
	}
	version := func(task string) int {
		return scalar[int](ctx, t, store, `SELECT version FROM tasks WHERE id=$1`, task)
	}
	inTx := func(t *testing.T, write func(ctx context.Context) error) {
		t.Helper()
		if err := store.InTx(ctx, write); err != nil {
			t.Fatal(err)
		}
	}
	assign := func(task string, ids ...string) string {
		return fmt.Sprintf(`{"assignee_ids":["%s"],"expected_version":%d}`, strings.Join(ids, `","`), version(task))
	}
	for name, tc := range map[string]struct {
		end        func(t *testing.T, task, stays string)
		reason     string
		otherStays bool
	}{
		"card update": {func(t *testing.T, task, stays string) {
			send(t, "PUT", "/tasks/"+task, assign(task, stays, seedHumanID))
		}, "no longer assigned", true},
		"bulk assignment in the triage": {func(t *testing.T, task, stays string) {
			mustExec(ctx, t, store, `UPDATE tasks SET triage_state='pending' WHERE id=$1`, task)
			send(t, "POST", "/triage/actions", `{"action":"assign","task_ids":["`+task+`"],"assignee_ids":["`+stays+`"]}`)
		}, "no longer assigned", true},
		"any other writer of the card": {func(t *testing.T, task, stays string) {
			inTx(t, func(ctx context.Context) error {
				card, err := repo.Get(ctx, seedTenantID, task)
				if err != nil {
					return err
				}
				card.AssigneeIDs = []string{stays}
				card.Version++
				return repo.Update(ctx, card, card.Version-1)
			})
		}, "no longer assigned", true},
		"cancelled": {func(t *testing.T, task, _ string) {
			send(t, "POST", "/tasks/"+task+"/cancel", `{"reason":"not needed"}`)
		}, "the card was cancelled", false},
		"archived": {func(t *testing.T, task, _ string) {
			send(t, "DELETE", "/tasks/"+task, ``)
		}, "the card was archived", false},
		"deleted": {func(t *testing.T, task, _ string) {
			mustExec(ctx, t, store, `DELETE FROM tasks WHERE id=$1`, task)
		}, "the card was deleted", false},
	} {
		t.Run(name, func(t *testing.T) {
			leaves, stays := newWorkingAgent(ctx, t, store, url, 1), newWorkingAgent(ctx, t, store, url, 1)
			task := newPlace(ctx, t, store, seedTenantID).task
			run := leaves.onTask(ctx, t, "claim", task).Data.Execution.ID
			send(t, "PUT", "/tasks/"+task, assign(task, leaves.id, stays.id, seedHumanID))
			if got := stays.onTask(ctx, t, "claim", task); got.status != http.StatusCreated {
				t.Fatalf("claim of an assigned card = %d %s", got.status, got.raw)
			}
			if got := leaves.work(ctx, t); got != "1 1 1" {
				t.Fatalf("adding an assignee left the agent with %q, want 1 1 1", got)
			}

			tc.end(t, task, stays.id)
			if got := leaves.work(ctx, t); got != "0 0 0" {
				t.Errorf("counter, open executions, cards = %q, want 0 0 0", got)
			}
			want := "0 0 0"
			if tc.otherStays {
				want = "1 1 1"
			}
			if got := stays.work(ctx, t); got != want {
				t.Errorf("the other agent has %q, want %q", got, want)
			}
			got, err := leaves.post(ctx, "executions/"+run+"/complete", `{}`)
			if err != nil || got.status != http.StatusConflict || got.Data.Error.Code != "conflict" || !strings.Contains(got.raw, tc.reason) {
				t.Errorf("result afterwards = %d %s %v, want a conflict with %q", got.status, got.raw, err, tc.reason)
			}
			// The only place is free again.
			if got := leaves.onTask(ctx, t, "claim", newPlace(ctx, t, store, seedTenantID).task); got.status != http.StatusCreated {
				t.Errorf("next claim = %d %s", got.status, got.raw)
			}
		})
	}
}

// Agents claim, release and report while somebody else takes them off the
// cards, one by one and several in one transaction.
func TestRemovalsAndClaimsInParallel(t *testing.T) {
	ctx, store := requireDatabase(t)
	const limit = 2
	url := startServer(ctx, t)
	token := adminToken(t, nil)
	repo := postgres.NewTaskRepo(store)
	agents := []workingAgent{newWorkingAgent(ctx, t, store, url, limit), newWorkingAgent(ctx, t, store, url, limit)}
	tasks := make([]string, limit+1)
	for i := range tasks {
		tasks[i] = newPlace(ctx, t, store, seedTenantID).task
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := map[string]int{}
	count := func(what string, status int, raw string, err error) {
		if err != nil || status >= 300 && status != http.StatusConflict {
			t.Errorf("%s = %d %s %v", what, status, raw, err)
		}
		if err == nil && status < 300 {
			mu.Lock()
			done[what]++
			mu.Unlock()
		}
	}
	for worker := range 6 {
		a := agents[worker%2]
		wg.Go(func() {
			for range 40 {
				task := tasks[rand.IntN(len(tasks))]
				card, err := repo.Get(ctx, seedTenantID, task)
				if err != nil {
					t.Error(err)
					return
				}
				got, err := a.post(ctx, "tasks/"+task+"/claim", fmt.Sprintf(`{"expected_version":%d}`, card.Version))
				count("claim", got.status, got.raw, err)
				if got.status == http.StatusCreated && rand.IntN(3) == 0 {
					got, err = a.post(ctx, "executions/"+got.Data.Execution.ID+"/complete", `{}`)
					count("complete", got.status, got.raw, err)
				}
			}
		})
	}
	for worker := range 4 {
		wg.Go(func() {
			for round := range 40 {
				if worker == 0 { // all cards in one transaction, as an automation may do
					err := store.InTx(ctx, func(ctx context.Context) error {
						for _, task := range tasks {
							card, err := repo.Get(ctx, seedTenantID, task)
							if err != nil {
								return err
							}
							card.AssigneeIDs = []string{}
							card.Version++
							if err := repo.Update(ctx, card, card.Version-1); err != nil {
								return err
							}
						}
						return nil
					})
					status := http.StatusOK
					if err != nil && strings.Contains(err.Error(), "concurrently") {
						status, err = http.StatusConflict, nil
					}
					count("remove from all", status, "", err)
					continue
				}
				task := tasks[rand.IntN(len(tasks))]
				card, err := repo.Get(ctx, seedTenantID, task)
				if err != nil {
					t.Error(err)
					return
				}
				ids := []string{``, `"` + agents[0].id + `"`, `"` + agents[0].id + `","` + agents[1].id + `"`}[round%3]
				status, raw, err := sendAs(ctx, token, url, "PUT", "/tasks/"+task, fmt.Sprintf(`{"assignee_ids":[%s],"expected_version":%d}`, ids, card.Version))
				count("update", status, raw, err)
			}
		})
	}
	wg.Wait()
	t.Logf("accepted: %v", done)
	for _, what := range []string{"claim", "complete", "update", "remove from all"} {
		if done[what] == 0 {
			t.Errorf("no %s was accepted, the test proves nothing about it", what)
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

// Ending executions costs no statement, for one card or for many.
func TestTakingAgentsOffCardsQueryBudget(t *testing.T) {
	counter := &statementCounter{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(counter))
	policies := apppolicy.NewService(postgres.NewPolicyRepo(store), apppolicy.WithReadLimits(limitedTenants{}))
	h := httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{Logger: quietLogger(),
		Tasks: apptask.NewService(postgres.NewTaskRepo(store), nil, apptask.NewTaskTypeService(postgres.NewTaskTypeRepo(store), policies),
			policies, postgres.NewOutboxPublisher(store), store, nil)}).Handler()
	a := newWorkingAgent(ctx, t, store, "", 9)
	assign := func(cards int, working bool) int {
		t.Helper()
		tasks := make([]string, cards)
		for i := range tasks {
			tasks[i] = newPlace(ctx, t, store, seedTenantID).task
			mustExec(ctx, t, store, `UPDATE tasks SET triage_state='pending', assignee_ids=jsonb_build_array($2::text) WHERE id=$1`, tasks[i], a.id)
			if working {
				mustExec(ctx, t, store, `INSERT INTO agent_executions (id, tenant_id, agent_id, task_id, status) VALUES (gen_random_uuid(),$1,$2,$3,'running')`, seedTenantID, a.id, tasks[i])
			}
		}
		counter.reset()
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/triage/actions",
			bytes.NewBufferString(`{"action":"assign","task_ids":["`+strings.Join(tasks, `","`)+`"],"assignee_ids":["`+seedHumanID+`"]}`))
		req.Header.Set("Authorization", "Bearer "+seededToken(t))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		statements := counter.snapshot()
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"failed":0`) {
			t.Fatalf("triage = %d %s", rec.Code, rec.Body)
		}
		if n := countStatements(statements, "agent_"); n != 0 {
			t.Errorf("%d statements about agents for %d cards:\n%s", n, cards, strings.Join(statements, "\n---\n"))
		}
		if got := a.work(ctx, t); got != "0 0 0" {
			t.Errorf("counter, open executions, cards = %q, want 0 0 0", got)
		}
		return len(statements)
	}
	for _, cards := range []int{1, 5} {
		if idle, working := assign(cards, false), assign(cards, true); idle != working {
			t.Errorf("%d cards take %d statements, and %d when an agent works on them", cards, idle, working)
		}
	}
}

func TestMigrationEndsLeftoverExecutions(t *testing.T) {
	ctx, store := requireDatabase(t)
	migration, err := os.ReadFile("../../migrations/000063_cancel_unassigned_executions.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	a := newWorkingAgent(ctx, t, store, "", 9)
	runs := map[string]string{}
	for card, change := range map[string]string{
		"held":       `UPDATE tasks SET title='still running' WHERE id=$1`,
		"unassigned": `UPDATE tasks SET assignee_ids='[]' WHERE id=$1`,
		"cancelled":  `UPDATE tasks SET cancelled_at=now() WHERE id=$1`,
		"archived":   `UPDATE tasks SET archived_at=now() WHERE id=$1`,
	} {
		task := newPlace(ctx, t, store, seedTenantID).task
		mustExec(ctx, t, store, `UPDATE tasks SET assignee_ids=jsonb_build_array($2::text) WHERE id=$1`, task, a.id)
		mustExec(ctx, t, store, change, task)
		runs[card] = scalar[string](ctx, t, store, `INSERT INTO agent_executions (id, tenant_id, agent_id, task_id, status)
			VALUES (gen_random_uuid(),$1,$2,$3,'running') RETURNING id::text`, seedTenantID, a.id, task)
	}
	for range 2 {
		mustExec(ctx, t, store, string(migration))
		for card, run := range runs {
			want := "cancelled"
			if card == "held" {
				want = "running"
			}
			if got := scalar[string](ctx, t, store, `SELECT status FROM agent_executions WHERE id=$1`, run); got != want {
				t.Errorf("execution of the %s card = %s, want %s", card, got, want)
			}
		}
	}
}
