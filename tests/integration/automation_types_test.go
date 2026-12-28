package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
)

func TestAutomationTypes(t *testing.T) {
	ctx, store := requireDatabase(t)
	const bob = "a1000000-0000-4000-8000-000000000002"
	url := startServer(ctx, t)
	startLoopWorker(ctx, t)

	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: seedHumanID, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	call := func(t *testing.T, method, path, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, url+"/api/v1/automations"+path, strings.NewReader(body))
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
		return resp.StatusCode, string(raw)
	}
	rule := func(key, trigger, actions string, enabled bool) string {
		raw, _ := json.Marshal(map[string]any{"key": key, "name": key, "enabled": enabled, "conditions": []any{},
			"trigger": map[string]string{"type": trigger}, "actions": json.RawMessage(actions)})
		return string(raw)
	}
	storeRule := func(t *testing.T, trigger, actions string) string {
		t.Helper()
		ruleID := id.NewID()
		mustExec(ctx, t, store, `INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, conditions, actions, execution_policy, created_by)
			VALUES ($1,$2,$3,$3,jsonb_build_object('type',$4::text),'[]',$5::jsonb,'{}',$6)`,
			ruleID, seedTenantID, "types-"+ruleID, trigger, actions, seedHumanID)
		t.Cleanup(func() {
			_, _ = store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, ruleID)
		})
		return ruleID
	}

	t.Run("assign_user", func(t *testing.T) {
		ruleID := storeRule(t, "workflow_transition", `[{"type":"assign_user","config":{"identity_id":"`+bob+`"}}]`)
		_, tasks := fixtureBoard(t, ctx, store, 1)
		card := tasks[0]
		mustExec(ctx, t, store, `UPDATE tasks SET assignee_ids=jsonb_build_array($2::text) WHERE id=$1`, card, seedHumanID)
		for range 2 { // the second run finds bob assigned
			evt := devent.New(seedTenantID, devent.TypeTaskTransitioned, "task", card, "human", seedHumanID, json.RawMessage(`{"to_state":"ready"}`))
			if err := postgres.NewOutboxPublisher(store).Publish(ctx, evt); err != nil {
				t.Fatal(err)
			}
		}
		settle(ctx, t, store, card)
		if got := countRuns(ctx, t, store, "completed", ruleID); got != 2 {
			t.Errorf("completed runs = %d, want 2; error: %s", got,
				scalar[string](ctx, t, store, `SELECT coalesce(max(error),'') FROM automation_runs WHERE automation_id=$1`, ruleID))
		}
		var assignees []string
		_ = json.Unmarshal([]byte(scalar[string](ctx, t, store, `SELECT assignee_ids::text FROM tasks WHERE id=$1`, card)), &assignees)
		if !slices.Equal(assignees, []string{seedHumanID, bob}) {
			t.Errorf("assignees = %v, want bob added to the existing one", assignees)
		}
		for _, eventType := range []string{devent.TypeTaskUpdated, devent.TypeTaskAssigned} {
			if got := scalar[int](ctx, t, store, `SELECT count(*)::int FROM domain_events WHERE aggregate_id=$1 AND type=$2 AND actor_id='automation'`, card, eventType); got != 1 {
				t.Errorf("%s events by the automation = %d, want 1", eventType, got)
			}
		}
	})

	t.Run("a rule that cannot run is refused", func(t *testing.T) {
		for name, tc := range map[string]struct{ trigger, actions, want string }{
			"trigger":        {"webhook_received", `[{"type":"add_tag","config":{"tag_key":"bug"}}]`, "workflow_transition"},
			"action":         {"workflow_transition", `[{"type":"assign_agent"}]`, "assign_user"},
			"missing config": {"workflow_transition", `[{"type":"create_comment"}]`, "requires body"},
		} {
			key := "types_" + strings.ReplaceAll(id.NewID(), "-", "_")
			code, body := call(t, http.MethodPost, "", rule(key, tc.trigger, tc.actions, true))
			_, _ = store.Exec(ctx, `DELETE FROM automation_definitions WHERE key=$1`, key)
			if code != http.StatusBadRequest || !strings.Contains(body, tc.want) {
				t.Errorf("%s: %d %s, want 400 mentioning %q", name, code, body, tc.want)
			}
		}
	})

	t.Run("an existing broken rule", func(t *testing.T) {
		const actions = `[{"type":"assign_agent"}]`
		ruleID := storeRule(t, "webhook_received", actions)
		code, body := call(t, http.MethodGet, "/"+ruleID, "")
		if code != http.StatusOK || !strings.Contains(body, `"problems":["trigger type`) || !strings.Contains(body, "actions[0]: action type") {
			t.Errorf("get = %d %s, want both problems", code, body)
		}
		if code, body := call(t, http.MethodPut, "/"+ruleID, rule("types", "webhook_received", actions, true)); code != http.StatusBadRequest {
			t.Errorf("saved enabled = %d %s, want 400", code, body)
		}
		if code, body := call(t, http.MethodPut, "/"+ruleID, rule("types", "webhook_received", actions, false)); code != http.StatusOK || !strings.Contains(body, `"enabled":false`) {
			t.Errorf("disable = %d %s", code, body)
		}
		if code, body := call(t, http.MethodDelete, "/"+ruleID, ""); code != http.StatusOK {
			t.Errorf("delete = %d %s", code, body)
		}
	})

	t.Run("a stale edit is refused", func(t *testing.T) {
		const actions = `[{"type":"add_tag","config":{"tag_key":"bug"}}]`
		ruleID := storeRule(t, "workflow_transition", actions)
		type saved struct {
			Data struct {
				Name    string `json:"name"`
				Version int    `json:"version"`
			} `json:"data"`
		}
		read := func(raw string) (out saved) {
			if err := json.Unmarshal([]byte(raw), &out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		put := func(name string, expected int, conditions, policy any) (int, string) {
			raw, _ := json.Marshal(map[string]any{"name": name, "enabled": true, "conditions": conditions,
				"trigger": map[string]string{"type": "workflow_transition"}, "actions": json.RawMessage(actions),
				"execution_policy": policy, "expected_version": expected})
			return call(t, http.MethodPut, "/"+ruleID, string(raw))
		}
		_, body := call(t, http.MethodGet, "/"+ruleID, "")
		opened := read(body).Data.Version

		code, body := put("First", opened, []any{}, map[string]any{})
		if code != http.StatusOK {
			t.Fatalf("first edit = %d %s", code, body)
		}
		first := read(body).Data.Version
		routing := map[string]any{"alert_fallback_recipients": []string{bob}}
		for name, policy := range map[string]any{"plain": map[string]any{}, "routing": routing} {
			if code, body := put("Second", opened, []any{}, policy); code != http.StatusConflict || !strings.Contains(body, "concurrency_conflict") || !strings.Contains(body, `"current_version":2`) {
				t.Errorf("%s: stale edit = %d %s, want 409 concurrency_conflict", name, code, body)
			}
		}
		if got := scalar[int](ctx, t, store, `SELECT count(*)::int FROM automation_routing_audit WHERE automation_id=$1`, ruleID); got != 0 {
			t.Errorf("a refused edit left %d routing audit entries", got)
		}
		if code, body := put("Third", first, []any{map[string]string{"type": "field"}}, routing); code != http.StatusBadRequest || !strings.Contains(body, "field name") {
			t.Errorf("a condition without a field = %d %s, want 400", code, body)
		}
		// The response of an edit carries the version the next one needs.
		if code, body := put("Third", first, []any{}, routing); code != http.StatusOK || read(body).Data.Name != "Third" {
			t.Errorf("edit from the latest state = %d %s", code, body)
		}
		if got := scalar[int](ctx, t, store, `SELECT count(*)::int FROM automation_routing_audit WHERE automation_id=$1`, ruleID); got != 1 {
			t.Errorf("routing audit entries = %d, want 1", got)
		}
		if code, body := put("Unchecked", 0, []any{}, routing); code != http.StatusOK || read(body).Data.Version != first+2 {
			t.Errorf("edit without a version = %d %s, want 200 at version %d", code, body, first+2)
		}
	})

	t.Run("two simultaneous edits", func(t *testing.T) {
		ruleID := storeRule(t, "workflow_transition", `[{"type":"add_tag","config":{"tag_key":"bug"}}]`)
		codes := make(chan int, 8)
		for range cap(codes) {
			go func() {
				req, _ := http.NewRequestWithContext(ctx, http.MethodPut, url+"/api/v1/automations/"+ruleID, strings.NewReader(
					`{"name":"x","trigger":{"type":"workflow_transition"},"actions":[{"type":"add_tag","config":{"tag_key":"bug"}}],"expected_version":1}`))
				req.Header.Set("Authorization", "Bearer "+token)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					codes <- 0
					return
				}
				resp.Body.Close()
				codes <- resp.StatusCode
			}()
		}
		got := map[int]int{}
		for range cap(codes) {
			got[<-codes]++
		}
		if got[http.StatusOK] != 1 || got[http.StatusConflict] != cap(codes)-1 {
			t.Errorf("statuses = %v, want one 200 and the rest 409", got)
		}
	})

	t.Run("deleting a rule deletes its history", func(t *testing.T) {
		ruleID := storeRule(t, "workflow_transition", `[{"type":"add_tag","config":{"tag_key":"bug"}}]`)
		mustExec(ctx, t, store, `INSERT INTO automation_runs (id, tenant_id, automation_id, trigger_event, status) VALUES ($1,$2,$3,'x','completed')`,
			id.NewID(), seedTenantID, ruleID)
		for query, want := range map[string]int{"?expected_version=x": http.StatusBadRequest, "?expected_version=2": http.StatusConflict} {
			if code, body := call(t, http.MethodDelete, "/"+ruleID+query, ""); code != want {
				t.Errorf("delete %s = %d %s, want %d", query, code, body, want)
			}
		}
		if got := countRuns(ctx, t, store, "completed", ruleID); got != 1 {
			t.Errorf("a refused delete left %d runs, want 1", got)
		}
		if code, body := call(t, http.MethodDelete, "/"+ruleID+"?expected_version=1", ""); code != http.StatusOK {
			t.Fatalf("delete = %d %s", code, body)
		}
		if got := countRuns(ctx, t, store, "completed", ruleID); got != 0 {
			t.Errorf("runs left = %d, want 0", got)
		}
	})

	t.Run("catalog", func(t *testing.T) {
		code, body := call(t, http.MethodGet, "/catalog", "")
		if code != http.StatusOK || !strings.Contains(body, `"assign_user"`) || strings.Contains(body, `"assign_agent"`) || strings.Contains(body, `"webhook_received"`) {
			t.Errorf("catalog = %d %s", code, body)
		}
	})
}
