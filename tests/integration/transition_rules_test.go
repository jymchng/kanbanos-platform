package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	appaudit "github.com/kanbanos/platform/internal/application/audit"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

// TestTransitionRulesOverREST publishes a workflow with rules and drives it
// through the real endpoints, seeded roles and seeded agent capabilities.
func TestTransitionRulesOverREST(t *testing.T) {
	ctx, store := requireDatabase(t)
	const (
		bob        = "a1000000-0000-4000-8000-000000000002" // member
		otherAdmin = "a1000000-0000-4000-8000-000000000011" // tenant_admin of the other seeded tenant
		otherID    = "a0000000-0000-4000-8000-000000000002"
	)
	workflows := appworkflow.NewService(postgres.NewWorkflowRepo(store))
	workflowID, key := id.NewID(), "rules_"+id.NewID()[:8]
	document := json.RawMessage(`{"_key":"` + key + `","name":"Rules","initial_state":"backlog",
		"states":[{"key":"backlog","label":"Backlog","category":"open","is_initial":true},
		          {"key":"review","label":"Review","category":"active"},
		          {"key":"done","label":"Done","category":"done","is_terminal":true}],
		"transitions":[
		  {"key":"submit","from":"backlog","to":"review","label":"Submit",
		   "rules":[{"effect":"allow","type":"capability","values":["backend-development"]}]},
		  {"key":"skip","from":"backlog","to":"done","label":"Skip","required_permissions":["approve"]},
		  {"key":"approve","from":"review","to":"done","label":"Approve",
		   "rules":[{"effect":"allow","type":"role","values":["tenant_admin","member"]},{"effect":"deny","type":"assignee"}]}]}`)
	if issues := appworkflow.ValidateDefinitionDocument(document); len(issues) > 0 {
		t.Fatalf("document issues: %v", issues)
	}
	if err := workflows.MaterializePublished(ctx, seedTenantID, workflowID, 1, document); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = store.Exec(c, `DELETE FROM workflow_definitions WHERE id=$1`, workflowID)
	})
	_, taskIDs := fixtureBoard(t, ctx, store, 1)
	task := taskIDs[0]
	mustExec(ctx, t, store, `UPDATE tasks SET workflow_key=$2, assignee_ids=jsonb_build_array($3::text) WHERE id=$1`, task, key, bob)
	mustExec(ctx, t, store, `INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state)
		VALUES ($1, $2, $3, 1, $4, 'backlog')`, id.NewID(), seedTenantID, key, task)

	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	tasks := apptask.NewService(postgres.NewTaskRepo(store), workflows, nil, policies, postgres.NewOutboxPublisher(store), store, nil)
	srv := httptest.NewServer(httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger: quietLogger(), Tasks: tasks, Workflows: workflows, Audit: appaudit.NewService(postgres.NewAuditRepo(store), policytest.AllowAll{}),
	}).Handler())
	defer srv.Close()

	call := func(tenant, who, kind, method string, body any, out any) int {
		t.Helper()
		token, err := authx.IssueToken([]byte(authSecret), map[string]any{
			authx.ClaimSub: who, authx.ClaimTenant: tenant, authx.ClaimType: kind,
		}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(body)
		req, err := http.NewRequestWithContext(ctx, method, srv.URL+"/api/v1/tasks/"+task+"/transitions", bytes.NewReader(encoded))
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
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s: %v (%s)", method, err, raw)
		}
		return resp.StatusCode
	}
	type listing struct {
		Data []struct {
			Key          string `json:"key"`
			Allowed      bool   `json:"allowed"`
			DeniedReason string `json:"denied_reason"`
		} `json:"data"`
	}
	type failure struct {
		Data struct {
			Error struct {
				Code    string `json:"code"`
				Details struct {
					Key     string   `json:"transition_key"`
					Reason  string   `json:"reason"`
					Matched []string `json:"matched_rules"`
				} `json:"details"`
			} `json:"error"`
		} `json:"data"`
	}
	execute := func(who, kind, transition string) (int, failure) {
		t.Helper()
		var f failure
		return call(seedTenantID, who, kind, http.MethodPost, map[string]string{"transition_key": transition}, &f), f
	}

	var list listing
	if code := call(seedTenantID, bob, "human", http.MethodGet, nil, &list); code != http.StatusOK || len(list.Data) != 2 {
		t.Fatalf("listing = %d %+v, want both transitions", code, list)
	}
	for _, tr := range list.Data {
		if tr.Allowed || tr.DeniedReason == "" {
			t.Errorf("bob's %s = %+v, want denied with a reason", tr.Key, tr)
		}
	}
	if code, f := execute(bob, "human", "submit"); code != http.StatusForbidden || f.Data.Error.Code != "forbidden" ||
		f.Data.Error.Details.Reason != "allowed only for capability backend-development" {
		t.Fatalf("bob submits: %d %+v", code, f)
	}
	if code, f := execute(bob, "human", "skip"); code != http.StatusForbidden {
		t.Fatalf("bob skips without the approve permission: %d %+v", code, f)
	}
	if code, f := execute(seedAgentID, "agent", "submit"); code != http.StatusOK {
		t.Fatalf("the capable agent submits: %d %+v", code, f)
	}

	// Bob's role is allowed, but he is the assignee: deny wins.
	if code, f := execute(bob, "human", "approve"); code != http.StatusForbidden || f.Data.Error.Details.Key != "approve" ||
		len(f.Data.Error.Details.Matched) != 1 || f.Data.Error.Details.Matched[0] != "deny:assignee" {
		t.Fatalf("the assignee approves: %d %+v", code, f)
	}
	var foreign failure
	if code := call(otherID, otherAdmin, "human", http.MethodGet, nil, &foreign); code != http.StatusNotFound {
		t.Fatalf("another tenant's admin lists the transitions: %d", code)
	}
	if code := call(otherID, otherAdmin, "human", http.MethodPost, map[string]string{"transition_key": "approve"}, &foreign); code != http.StatusNotFound {
		t.Fatalf("another tenant's admin approves: %d", code)
	}
	if got := scalar[string](ctx, t, store, `SELECT state_key FROM tasks WHERE id=$1`, task); got != "review" {
		t.Fatalf("state after denials = %q, want review", got)
	}
	if code, f := execute(seedHumanID, "human", "approve"); code != http.StatusOK {
		t.Fatalf("the admin approves: %d %+v", code, f)
	}
}
