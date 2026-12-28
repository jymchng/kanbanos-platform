package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appaudit "github.com/kanbanos/platform/internal/application/audit"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
	mcpserver "github.com/kanbanos/platform/internal/transport/mcp"
)

// TestAgentSubmitsForReviewWithoutEdit drives the seeded software_dev workflow
// as the seeded agent, whose role has transition but not edit. submit_review
// has the guard field_exists pr_url, so the agent may set pr_url with the
// transition, over REST and MCP alike, and nothing else.
func TestAgentSubmitsForReviewWithoutEdit(t *testing.T) {
	ctx, store := requireDatabase(t)

	// A second workflow whose guard checks a value the agent must not set.
	workflows := appworkflow.NewService(postgres.NewWorkflowRepo(store))
	workflowID, valueKey := id.NewID(), "value_"+id.NewID()[:8]
	document := json.RawMessage(`{"_key":"` + valueKey + `","name":"Value","initial_state":"implementation",
		"states":[{"key":"implementation","label":"Implementation","category":"active","is_initial":true},
		          {"key":"review","label":"Review","category":"done","is_terminal":true}],
		"transitions":[{"key":"submit_review","from":"implementation","to":"review","label":"Submit",
		  "guards":[{"type":"field_equals","field":"pr_url","config":"https://x/approved"}]}]}`)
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

	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	tasks := apptask.NewService(postgres.NewTaskRepo(store), workflows,
		apptask.NewTaskTypeService(postgres.NewTaskTypeRepo(store), policies), policies, postgres.NewOutboxPublisher(store), store, nil)
	rest := httptest.NewServer(httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger: quietLogger(), Tasks: tasks, Workflows: workflows, Audit: appaudit.NewService(postgres.NewAuditRepo(store), policytest.AllowAll{}),
	}).Handler())
	defer rest.Close()
	mcp := mcpserver.NewServer(mcpserver.Deps{Tools: mcpserver.BuildTools(mcpserver.ToolDeps{Tasks: tasks})})

	// Each transport returns the application error code, or "" on success.
	transports := map[string]func(t *testing.T, task, attributes string) string{
		"REST": func(t *testing.T, task, attributes string) string {
			token, err := authx.IssueToken([]byte(authSecret), map[string]any{
				authx.ClaimSub: seedAgentID, authx.ClaimTenant: seedTenantID, authx.ClaimType: "agent",
			}, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, rest.URL+"/api/v1/tasks/"+task+"/transitions",
				bytes.NewReader([]byte(`{"transition_key":"submit_review","attributes":`+attributes+`}`)))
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
			var body struct {
				Data struct {
					Error struct {
						Code string `json:"code"`
					} `json:"error"`
				} `json:"data"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if (resp.StatusCode == http.StatusOK) != (body.Data.Error.Code == "") {
				t.Fatalf("status %d with code %q", resp.StatusCode, body.Data.Error.Code)
			}
			return body.Data.Error.Code
		},
		"MCP": func(t *testing.T, task, attributes string) string {
			agent := appctx.WithIdentity(ctx, appctx.IdentityContext{ID: seedAgentID, TenantID: seedTenantID, Type: appctx.ActorAgent})
			raw, err := json.Marshal(mcp.HandleJSONRPC(agent, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"transition_task",
				"arguments":{"task_id":"`+task+`","transition_key":"submit_review","attributes":`+attributes+`}}}`)))
			if err != nil {
				t.Fatal(err)
			}
			var body struct {
				Result json.RawMessage `json:"result"`
				Error  struct {
					Data struct {
						Code string `json:"code"`
					} `json:"data"`
				} `json:"error"`
			}
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			if (len(body.Result) > 0) != (body.Error.Data.Code == "") {
				t.Fatalf("response = %s", raw)
			}
			return body.Error.Data.Code
		},
	}
	for name, submit := range transports {
		for _, tc := range []struct {
			name, workflow, attributes, code string
		}{
			{"the field of a presence guard", "software_dev", `{"pr_url":"https://x/1"}`, ""},
			{"the field of a presence guard with a wrong type", "software_dev", `{"pr_url":7}`, "validation_failed"},
			{"any other field", "software_dev", `{"pr_url":"https://x/1","acceptance_criteria":"none"}`, "forbidden"},
			{"the field of a field_equals guard", valueKey, `{"pr_url":"https://x/approved"}`, "forbidden"},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				_, taskIDs := fixtureBoard(t, ctx, store, 1)
				task := taskIDs[0]
				mustExec(ctx, t, store, `UPDATE tasks SET workflow_key=$2, state_key='implementation', attributes='{"kept":"yes"}' WHERE id=$1`, task, tc.workflow)
				mustExec(ctx, t, store, `INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state)
					VALUES ($1, $2, $3, 1, $4, 'implementation')`, id.NewID(), seedTenantID, tc.workflow, task)

				if code := submit(t, task, tc.attributes); code != tc.code {
					t.Errorf("code = %q, want %q", code, tc.code)
				}
				state, stored := "implementation", `{"kept": "yes"}`
				if tc.code == "" {
					state, stored = "review", `{"kept": "yes", "pr_url": "https://x/1"}`
				}
				if got := scalar[string](ctx, t, store, `SELECT state_key FROM tasks WHERE id=$1`, task); got != state {
					t.Errorf("state = %q, want %q", got, state)
				}
				if got := scalar[string](ctx, t, store, `SELECT attributes::text FROM tasks WHERE id=$1`, task); strings.TrimSpace(got) != stored {
					t.Errorf("attributes = %s, want %s", got, stored)
				}
			})
		}
	}
}
