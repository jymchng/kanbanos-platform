package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appboard "github.com/kanbanos/platform/internal/application/board"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
)

// A rule saved through the API runs once when a card puts a column over its WIP
// limit, and assigns that card with the rights of the rule's owner.
func TestAutomationWIPLimitAssignsTheCard(t *testing.T) {
	ctx, store := requireDatabase(t)
	url := startServer(ctx, t)
	startLoopWorker(ctx, t)
	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: seedHumanID, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, in any) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(in)
		req, err := http.NewRequestWithContext(ctx, method, url+"/api/v1/automations"+path, strings.NewReader(string(raw)))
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
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}

	board, cards := fixtureBoard(t, ctx, store, 3)
	mustExec(ctx, t, store, `UPDATE board_definitions SET columns=$2::jsonb WHERE id=$1`, board,
		`[{"key":"todo","label":"To do","state_keys":["backlog"]},{"key":"doing","label":"Doing","state_keys":["implementation"],"wip_limit":1}]`)
	mustExec(ctx, t, store, `UPDATE tasks SET reporter_id=$2 WHERE board_id=$1`, board, seedHumanID)
	move := func(card, state string) {
		t.Helper()
		mustExec(ctx, t, store, `UPDATE tasks SET state_key=$2 WHERE id=$1`, card, state)
		if err := postgres.NewOutboxPublisher(store).Publish(ctx, devent.New(seedTenantID, devent.TypeTaskTransitioned, "task", card,
			"human", seedHumanID, json.RawMessage(`{}`))); err != nil {
			t.Fatal(err)
		}
		settle(ctx, t, store, card)
	}

	rule := map[string]any{"key": "wip_" + strings.ReplaceAll(id.NewID(), "-", "_"), "name": "Too much at once", "enabled": true,
		"trigger": map[string]any{"type": "wip_limit_exceeded", "config": map[string]string{"board_id": board, "column_key": "doing"}},
		"actions": []any{map[string]any{"type": "assign_user", "config": map[string]string{"identity_id": "reporter"}}}}
	code, body := call(http.MethodPost, "", rule)
	if code != http.StatusCreated {
		t.Fatalf("create the rule: %d %s", code, body)
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatal(err)
	}
	ruleID := created.Data.ID
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, ruleID)
	})

	for i, step := range []struct {
		card, state string
		runs        int
	}{
		{cards[0], "implementation", 0}, {cards[1], "implementation", 1}, {cards[2], "implementation", 1},
		{cards[2], "backlog", 1}, {cards[1], "backlog", 1}, {cards[2], "implementation", 2},
	} {
		move(step.card, step.state)
		if got := countRuns(ctx, t, store, "completed", ruleID); got != step.runs {
			t.Fatalf("step %d: %d completed runs, want %d", i+1, got, step.runs)
		}
	}
	assignees := func(card string) string {
		return scalar[string](ctx, t, store, `SELECT assignee_ids::text FROM tasks WHERE id=$1`, card)
	}
	if want := `["` + seedHumanID + `"]`; assignees(cards[0]) != "[]" || assignees(cards[1]) != want || assignees(cards[2]) != want {
		t.Errorf("assignees = %s, %s, %s; want only the cards that exceeded the limit to have their reporter",
			assignees(cards[0]), assignees(cards[1]), assignees(cards[2]))
	}

	code, body = call(http.MethodPost, "/"+ruleID+"/dry-run", nil)
	if code != http.StatusOK || !strings.Contains(body, `"count":2,"limit":1,"over":true`) {
		t.Errorf("dry run = %d %s", code, body)
	}

	// The owner loses the right to assign: the run fails and says so.
	stranger := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, username, display_name, status) VALUES ($1,$2,'human',$3,'Stranger','active')`,
		stranger, seedTenantID, "stranger-"+stranger)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM identities WHERE id=$1`, stranger) })
	mustExec(ctx, t, store, `UPDATE automation_definitions SET updated_by=$2 WHERE id=$1`, ruleID, stranger)
	mustExec(ctx, t, store, `UPDATE tasks SET assignee_ids='[]' WHERE id=$1`, cards[2])
	move(cards[2], "backlog")
	move(cards[2], "implementation")
	if reason := scalar[string](ctx, t, store, `SELECT coalesce(max(error),'') FROM automation_runs WHERE automation_id=$1 AND status='failed'`, ruleID); !strings.Contains(reason, "may not assign this card") {
		t.Errorf("failed run says %q", reason)
	}
	if got := assignees(cards[2]); got != "[]" {
		t.Errorf("assignees = %s, want none", got)
	}

	// The board goes: the rule shows it, and one of two workers records it once.
	mustExec(ctx, t, store, `UPDATE board_definitions SET archived_at=now() WHERE id=$1`, board)
	if _, body = call(http.MethodGet, "/"+ruleID, nil); !strings.Contains(body, "is archived") {
		t.Errorf("get = %s, want the archived board among its problems", body)
	}
	repo := postgres.NewAutomationRepo(store)
	svc := appautomation.NewService(repo, policytest.AllowAll{}, nil).
		WithBoardLoads(appboard.NewLoadReader(postgres.NewBoardRepo(store), postgres.NewTaskRepo(store)))
	var wait sync.WaitGroup
	for range 4 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if err := svc.ScanWIPRules(ctx, time.Now(), store.InSteps); err != nil {
				t.Error(err)
			}
		}()
	}
	wait.Wait()
	if got := scalar[int](ctx, t, store, `SELECT count(*)::int FROM automation_runs WHERE automation_id=$1 AND error LIKE '%is archived'`, ruleID); got != 1 {
		t.Errorf("%d runs about the archived board, want 1", got)
	}

	// Several workers see the same column: one runs the rule.
	var first atomic.Int32
	for range 4 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			ok, err := repo.MarkWIPOver(ctx, seedTenantID, ruleID, dautomation.WIPColumn{BoardID: board, ColumnKey: "new"})
			if err != nil {
				t.Error(err)
			}
			if ok {
				first.Add(1)
			}
		}()
	}
	wait.Wait()
	if first.Load() != 1 {
		t.Errorf("%d workers were first, want 1", first.Load())
	}
}
