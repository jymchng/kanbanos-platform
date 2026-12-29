package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
)

// readyMade is one ready-made rule at work.
type readyMade struct {
	provoke func()
	// effects counts what the rule did where it should, and where it should not.
	effects func() (wanted, unwanted int)
}

// TestReadyMadeRules saves every rule the web app offers through the API, as the
// web app sends it, and lets the real worker run it. The file comes from
// web/src/features/admin/__tests__/readyMadeRules.test.ts.
func TestReadyMadeRules(t *testing.T) {
	_, store := requireDatabase(t)
	// The worker scans for due, stale and scheduled rules once a minute.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	raw, err := os.ReadFile("testdata/ready_made_rules.json")
	if err != nil {
		t.Fatal(err)
	}
	var offered map[string]json.RawMessage
	if err := json.Unmarshal(raw, &offered); err != nil {
		t.Fatal(err)
	}

	url := startServer(ctx, t)
	const agent = "a2000000-0000-4000-8000-000000000001"
	call := func(subject, kind, path string, in any) string {
		t.Helper()
		token, err := authx.IssueToken([]byte(authSecret), map[string]any{
			authx.ClaimSub: subject, authx.ClaimTenant: seedTenantID, authx.ClaimType: kind}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/api/v1"+path, strings.NewReader(string(body)))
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
		answer, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 300 {
			t.Fatalf("POST %s: %d %s", path, resp.StatusCode, answer)
		}
		var out struct {
			Data struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.Unmarshal(answer, &out); err != nil {
			t.Fatal(err)
		}
		return out.Data.ID
	}

	// Somebody who is told of nothing but by these rules.
	person := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, username, display_name, status) VALUES ($1,$2,'human',$3,'Rita','active')`,
		person, seedTenantID, "rita-"+person)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM notifications WHERE recipient_id=$1`, person)
		_, _ = store.Exec(context.Background(), `DELETE FROM identities WHERE id=$1`, person)
	})
	board, cards := fixtureBoard(t, ctx, store, 9)
	_, elsewhere := fixtureBoard(t, ctx, store, 3)
	mustExec(ctx, t, store, `UPDATE board_definitions SET columns=$2::jsonb WHERE id=$1`, board,
		`[{"key":"todo","label":"To do","state_keys":["backlog","ready"]},{"key":"doing","label":"Doing","state_keys":["implementation"],"wip_limit":1}]`)

	ruleIDs := map[string]string{}
	told := func(rule, resource string) int {
		return scalar[int](ctx, t, store, `SELECT count(*)::int FROM notifications WHERE recipient_id=$1 AND resource_id=$2 AND title LIKE '%'||$3`,
			person, resource, rule)
	}
	assigned := func(card string) int {
		return scalar[int](ctx, t, store, `SELECT count(*)::int FROM tasks WHERE id=$1 AND assignee_ids ? $2`, card, person)
	}
	move := func(card, transition string) {
		t.Helper()
		call(seedHumanID, "human", "/tasks/"+card+"/transitions", map[string]string{"transition_key": transition})
	}
	create := func(kind string, attributes map[string]string) string {
		t.Helper()
		card := call(seedHumanID, "human", "/tasks", map[string]any{"workspace_id": seedWorkspaceID, "board_id": board,
			"type_key": kind, "title": "New " + kind, "attributes": attributes})
		cleanupTask(t, ctx, store, card)
		return card
	}
	overdue := func(card string) {
		mustExec(ctx, t, store, `UPDATE tasks SET due_date=now()-interval '1 hour' WHERE id=$1`, card)
	}
	still := func(card string, days int, assignees string) {
		mustExec(ctx, t, store, `UPDATE tasks SET assignee_ids=$2::jsonb WHERE id=$1`, card, assignees)
		mustExec(ctx, t, store, `INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state, entered_at)
			VALUES ($1,$2,'software_dev',1,$3,'backlog',now()-make_interval(days => $4))`, id.NewID(), seedTenantID, card, days)
	}
	ritas := `["` + person + `"]`
	for _, card := range cards[4:] { // these move
		still(card, 0, `[]`)
	}
	// It moves to "ready", like cards[4:7] do. The rules for that state look at any board.
	mustExec(ctx, t, store, `UPDATE tasks SET reporter_id=$2, tags='["typed"]' WHERE id=$1`, cards[8], person)
	tag := "ready_" + id.NewID()[:8]
	mustExec(ctx, t, store, `INSERT INTO tags (id, tenant_id, key, name) VALUES ($1,$2,$3,$3)`, id.NewID(), seedTenantID, tag)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM tags WHERE key=$1`, tag) })

	var bug, task, failed, fine string
	scenarios := map[string]readyMade{
		"overdue": {
			provoke: func() { overdue(cards[0]); overdue(elsewhere[0]) },
			effects: func() (int, int) {
				return told("OVERDUE HERE", cards[0]), told("OVERDUE HERE", elsewhere[0]) + told("OVERDUE HERE", cards[1])
			},
		},
		"overdue_anywhere": {
			provoke: func() {},
			effects: func() (int, int) { return told("OVERDUE ANYWHERE", elsewhere[0]), told("OVERDUE ANYWHERE", cards[1]) },
		},
		"not_moving": {
			provoke: func() {
				still(cards[2], 4, ritas)
				still(cards[3], 2, ritas)
				still(elsewhere[1], 4, ritas)
				still(elsewhere[2], 4, `[]`)
			},
			effects: func() (int, int) {
				return told("STILL HERE", cards[2]), told("STILL HERE", cards[3]) + told("STILL HERE", elsewhere[1])
			},
		},
		"not_moving_anywhere": {
			provoke: func() {},
			effects: func() (int, int) {
				// A run for the card without an assignee would fail.
				return told("STILL ANYWHERE", elsewhere[1]), told("STILL ANYWHERE", cards[3]) +
					countRuns(ctx, t, store, "failed", ruleIDs["not_moving_anywhere"])
			},
		},
		"column_full": {
			provoke: func() {
				for _, card := range cards[4:6] {
					move(card, "ready_it")
					move(card, "start_impl")
					settle(ctx, t, store, card)
				}
			},
			effects: func() (int, int) { return told("COLUMN FULL", cards[5]), told("COLUMN FULL", cards[4]) },
		},
		"assign_new": {
			provoke: func() { bug, task = create("bug", map[string]string{"severity": "minor"}), create("task", nil) },
			effects: func() (int, int) { return assigned(bug), assigned(task) },
		},
		"to_reporter": {
			provoke: func() {
				mustExec(ctx, t, store, `UPDATE tasks SET reporter_id=$2 WHERE id=ANY($1::uuid[])`, cards[6:8], person)
				move(cards[6], "ready_it")
			},
			effects: func() (int, int) {
				// The sentence says that the reporter is told too.
				return min(assigned(cards[6]), scalar[int](ctx, t, store,
					`SELECT count(*)::int FROM notifications WHERE recipient_id=$1 AND resource_id=$2 AND title NOT LIKE '%REPORTER TOLD'`, person, cards[6])), assigned(cards[7])
			},
		},
		"tell_reporter": {
			provoke: func() {
				move(cards[8], "ready_it")
			},
			effects: func() (int, int) {
				return told("REPORTER TOLD", cards[8]), told("REPORTER TOLD", cards[7])
			},
		},
		"tag_state": {
			provoke: func() {},
			effects: func() (int, int) {
				count := func(card, tags string) int {
					return scalar[int](ctx, t, store, `SELECT count(*)::int FROM tasks WHERE id=$1 AND `+tags, card, tag)
				}
				return count(cards[8], `tags=jsonb_build_array('typed', $2::text)`), count(cards[7], `tags ? $2`)
			},
		},
		"comment_state": {
			provoke: func() {},
			effects: func() (int, int) {
				count := func(card string) int {
					return scalar[int](ctx, t, store, `SELECT count(*)::int FROM task_comments
						WHERE task_id=$1 AND automation_name='COMMENTED' AND body=E'Please check\nthe result'`, card)
				}
				return count(cards[8]), count(cards[7])
			},
		},
		"every_monday": {
			provoke: func() {
				mustExec(ctx, t, store, `UPDATE automation_definitions SET scheduled_from=now()-interval '7 days' WHERE id=$1`, ruleIDs["every_monday"])
			},
			effects: func() (int, int) {
				count := func(where string) int {
					return scalar[int](ctx, t, store, `SELECT count(*)::int FROM tasks WHERE title='Weekly review' AND `+where, board)
				}
				return count(`board_id=$1 AND type_key='task'`), count(`(board_id IS DISTINCT FROM $1 OR type_key<>'task')`)
			},
		},
		"agent_failed": {
			provoke: func() {
				run := func() string {
					execution := id.NewID()
					mustExec(ctx, t, store, `INSERT INTO agent_executions (id, tenant_id, agent_id, task_id, status) VALUES ($1,$2,$3,$4,'running')`,
						execution, seedTenantID, agent, cards[1])
					t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM agent_executions WHERE id=$1`, execution) })
					return execution
				}
				failed, fine = run(), run()
				call(agent, "agent", "/agent/executions/"+failed+"/fail", map[string]string{"error": "out of memory"})
				call(agent, "agent", "/agent/executions/"+fine+"/complete", map[string]any{})
			},
			effects: func() (int, int) {
				count := func(execution string) int {
					return scalar[int](ctx, t, store, `SELECT count(*)::int FROM notifications WHERE recipient_id=$1 AND resource_id=$2`, person, execution)
				}
				return count(failed), count(fine)
			},
		},
	}
	// The name of a rule is the title of its message.
	names := map[string]string{"overdue": "OVERDUE HERE", "overdue_anywhere": "OVERDUE ANYWHERE", "not_moving": "STILL HERE",
		"not_moving_anywhere": "STILL ANYWHERE", "column_full": "COLUMN FULL", "tell_reporter": "REPORTER TOLD", "comment_state": "COMMENTED"}

	var order []string
	for name, rule := range offered {
		if _, ok := scenarios[name]; !ok {
			t.Fatalf("the web app offers %q, for which there is no scenario", name)
		}
		order = append(order, name)
		filled := strings.NewReplacer("PERSON", person, "BOARD", board, "TAG", tag).Replace(string(rule))
		var draft map[string]any
		if err := json.Unmarshal([]byte(filled), &draft); err != nil {
			t.Fatal(err)
		}
		draft["key"] = "ready_" + strings.ReplaceAll(id.NewID(), "-", "_")
		if names[name] != "" {
			draft["name"] = names[name]
		}
		ruleID := call(seedHumanID, "human", "/automations", draft)
		ruleIDs[name] = ruleID
		t.Cleanup(func() {
			_, _ = store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, ruleID)
		})
	}
	if len(offered) != len(scenarios) {
		t.Fatalf("%d rules offered, %d scenarios", len(offered), len(scenarios))
	}
	t.Cleanup(func() { deleteCreatedCards(t, store, board) })
	slices.Sort(order)

	startLoopWorker(ctx, t)
	for _, name := range order {
		scenarios[name].provoke()
	}
	for _, name := range order {
		t.Run(name, func(t *testing.T) {
			var wanted, unwanted int
			for deadline := time.Now().Add(90 * time.Second); wanted == 0 && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
				wanted, unwanted = scenarios[name].effects()
			}
			if wanted != 1 || unwanted != 0 {
				t.Errorf("did it %d times where it should and %d times where it should not, want 1 and 0; runs: %s", wanted, unwanted,
					scalar[string](ctx, t, store, `SELECT coalesce(string_agg(status||' '||coalesce(error,''), '; '),'none') FROM automation_runs WHERE automation_id=$1`, ruleIDs[name]))
			}
		})
	}
	// Everything has run by now: nothing was done twice or in the wrong place.
	for _, name := range order {
		if wanted, unwanted := scenarios[name].effects(); wanted != 1 || unwanted != 0 {
			t.Errorf("%s: at the end %d and %d, want 1 and 0", name, wanted, unwanted)
		}
	}
}

// deleteCreatedCards removes the cards that rules created on a fixture board.
func deleteCreatedCards(t *testing.T, store *postgres.Store, board string) {
	t.Helper()
	for _, table := range []string{
		`workflow_instances WHERE task_id IN (SELECT id FROM tasks WHERE board_id=$1::uuid)`,
		`domain_events WHERE aggregate_id IN (SELECT id::text FROM tasks WHERE board_id=$1::uuid)`,
		`tasks WHERE board_id=$1::uuid AND title='Weekly review'`,
	} {
		if _, err := store.Exec(context.Background(), fmt.Sprintf(`DELETE FROM %s`, table), board); err != nil {
			t.Errorf("clean up: %v", err)
		}
	}
}
