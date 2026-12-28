package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
)

// exemptReadPaths are the read endpoints, MCP tools and resources that need no
// ReadScope, by reason. Together with policy.PendingReadPaths and, later, the
// covered ones they must name every path there is.
var exemptReadPaths = map[string][]string{
	"the caller's own settings and messages": {
		"GET /me", "GET /agent/me", "GET /agent/messages", "GET /agent/messages/stream",
		"GET /notification-mutes", "GET /notification-preferences",
		"GET /notification-rules", "GET /saved-searches", "GET /saved-searches/{id}",
		"resource platform://identity/me", "tool get_my_identity", "tool get_my_memberships",
		"tool receive_agent_messages",
	},
	"people, roles and settings of the tenant, no cards": {
		"GET /agent/capabilities", "GET /agent/endpoints", "GET /agent/topics", "GET /agents", "GET /agents/{id}",
		"GET /automations/catalog", "GET /automations/routing-schema",
		"GET /automations/{id}/alert-state", "GET /automations/{id}/alerts", "GET /components", "GET /configurations",
		"GET /configurations/export", "GET /configurations/{id}", "GET /configurations/{id}/diff",
		"GET /configurations/{id}/effective", "GET /configurations/{id}/validate", "GET /configurations/{id}/versions",
		"GET /configurations/{id}/versions/{version}", "GET /feature-flags", "GET /feature-flags/{key}",
		"GET /hierarchy-schemas/{schemaID}/node-types", "GET /hierarchy-schemas/{schemaID}/rules", "GET /identities",
		"GET /identities/{id}", "GET /identities/{id}/credentials", "GET /policies/rules", "GET /roles",
		"GET /health", "GET /tag-categories", "GET /tags", "GET /task-types", "GET /tenants", "GET /tenants/{id}", "GET /versions",
		"GET /workflows", "GET /workflows/{key}", "GET /workspaces", "GET /workspaces/{id}",
		"resource platform://workflows/{workflow_key}", "resource platform://workspaces", "tool get_agent",
		"tool list_accessible_workspaces", "tool list_agent_endpoints", "tool list_agents", "tool list_task_types",
		"tool list_workflows",
	},
	"needs a tenant-wide role": {
		"GET /analytics", "GET /failed-steps", "GET /automations/{id}/routing-audit", "GET /automations/{id}/routing-audit/export",
		"GET /milestones", "GET /milestones/{id}", "GET /milestones/{id}/release-notes",
		"GET /tenants/{id}/reading",
		"GET /webhooks", "GET /webhooks/deliveries", "GET /webhooks/deliveries/{id}", "GET /webhooks/{id}",
		"GET /worklogs/rollup",
	},
	"entities are not limited": {
		"GET /entities", "GET /entities/{id}", "GET /entities/{id}/relationships", "GET /entity-types",
	},
	"changes something, and a refusal says no more than \"not found\"": {
		"tool ack_agent_event", "tool ack_agent_message", "tool add_execution_progress", "tool add_task_comment",
		"tool cancel_task", "tool claim_task", "tool complete_agent_execution", "tool complete_task",
		"tool create_agent_subscription", "tool create_handoff", "tool create_task", "tool create_task_relationship",
		"tool delegate_task", "tool delete_agent_subscription", "tool fail_agent_execution", "tool file_card",
		"tool heartbeat_agent_presence", "tool mark_all_inbox_read", "tool mark_inbox_read", "tool record_review_verdict",
		"tool release_task", "tool reopen_task", "tool request_review", "tool resolve_task_comment",
		"tool send_agent_message", "tool transition_task", "tool update_agent_subscription", "tool update_task",
	},
}

// coveredReadPaths apply ReadScope. Each part of the work adds a list of its own.
var coveredReadPaths = slices.Concat(coveredCards, coveredBoards, coveredMessages)

var coveredCards = []string{
	"GET /tasks", "GET /tasks/{id}", "GET /tasks/{id}/attachments", "GET /attachments/{id}/content",
	"GET /tasks/{id}/comments", "GET /tasks/{id}/engagement", "GET /tasks/{id}/handoffs", "GET /tasks/{id}/history",
	"GET /tasks/{id}/reactions", "GET /tasks/{id}/relationships", "GET /tasks/{id}/reviews", "GET /tasks/{id}/timeline",
	"GET /tasks/{id}/transitions", "GET /tasks/{id}/versions", "GET /tasks/{id}/worklogs", "GET /agent/tasks",
	"GET /agent/tasks/filed", "GET /agent/tasks/{id}/transitions", "GET /triage", "GET /review-queue",
	"tool list_my_tasks", "tool list_available_tasks", "tool search_tasks", "tool get_task",
	"tool get_available_transitions", "tool list_task_comments", "tool list_task_relationships", "tool list_reviews",
	"tool get_review_queue", "tool list_handoffs", "tool list_filed_cards", "resource platform://tasks/{task_id}",
	"resource platform://tasks/{task_id}/activity",
}

var coveredBoards = []string{
	"GET /search", "GET /tags/for-target", "tool search_everything", "GET /boards", "GET /boards/{id}", "GET /boards/{id}/activity",
	"GET /boards/{id}/cycles", "GET /boards/{id}/export", "GET /boards/{id}/snapshot", "GET /boards/{id}/velocity",
	"GET /cycles/{id}/burndown", "GET /cycles/{id}/tasks", "GET /hierarchy-nodes/{id}", "GET /hierarchy-nodes/{id}/ancestors",
	"GET /hierarchy-nodes/{id}/children", "GET /hierarchy-nodes/{id}/descendants", "GET /hierarchy-nodes/{id}/relationships",
	"GET /hierarchy/search", "GET /activity", "GET /automations", "GET /automations/{id}", "GET /memberships", "GET /card-templates",
	"GET /card-templates/{id}", "GET /views", "tool list_boards", "tool get_board", "tool list_hierarchy_children",
	"tool get_hierarchy_ancestors", "tool get_hierarchy_descendants", "tool get_hierarchy_node", "tool search_hierarchy",
	"resource platform://hierarchy/{node_id}", "resource platform://boards/{board_id}",
}

// TestReadPaths compares, for every REST read, MCP tool and MCP resource, what a
// person limited to one project gets while the rest of the tenant exists and
// after it is gone. A path that limits reading answers the same both times, also
// for the ids of hidden records. A pending path must differ, or it does not
// belong on the list any more; a new path fails until it is classified.
func TestReadPaths(t *testing.T) {
	ctx, store := requireDatabase(t)
	t.Setenv("MCP_HTTP_ENABLED", "true")
	t.Setenv("MCP_RATE_LIMIT_ENABLED", "false")
	bin := buildServer(ctx, t)
	tenant, ownNode, ownBoard, ownCard := id.NewID(), id.NewID(), id.NewID(), id.NewID()
	t.Cleanup(func() { deleteTenant(t, store, tenant) })
	mustExec(ctx, t, store, strings.NewReplacer(":owner", tenant, ":absent", id.NewID(), ":unassigned", id.NewID()).Replace(tenantSweepSQL))
	// Every record and reference above has the tenant's id, the person too.
	mustExec(ctx, t, store, `UPDATE memberships SET resource_type='hierarchy_node', resource_id=$2, workspace_id=NULL, role_keys=jsonb_build_array($1::text)
		WHERE tenant_id::text=$1`, tenant, ownNode)
	mustExec(ctx, t, store, `UPDATE tasks SET assignee_ids=jsonb_build_array($1::text) WHERE id::text=$1`, tenant)
	mustExec(ctx, t, store, `UPDATE tasks SET triage_state='pending', description=tenant_id::text, board_id=tenant_id WHERE tenant_id=$1 AND title='child'`, tenant)
	mustExec(ctx, t, store, `UPDATE tag_bindings SET target_type='task' WHERE tenant_id=$1`, tenant)
	mustExec(ctx, t, store, `UPDATE audit_events SET resource_type='task' WHERE tenant_id=$1`, tenant)
	mustExec(ctx, t, store, `UPDATE agent_presence SET task_ids=jsonb_build_array(tenant_id) WHERE tenant_id=$1`, tenant)
	mustExec(ctx, t, store, `UPDATE notifications SET resource_type='task' WHERE tenant_id=$1`, tenant)
	mustExec(ctx, t, store, `UPDATE email_deliveries SET resource_type='task' WHERE tenant_id=$1`, tenant)
	mustExec(ctx, t, store, `UPDATE agent_event_deliveries SET aggregate_type='task' WHERE tenant_id=$1`, tenant)
	// How many cards an agent works on is meant to include hidden ones: it tells
	// whether the agent is free, and names no card.
	mustExec(ctx, t, store, `UPDATE agent_executions SET status='completed' WHERE tenant_id=$1`, tenant)
	// A message names a card only by the id its sender gave.
	mustExec(ctx, t, store, `UPDATE agent_messages SET task_id=NULL WHERE tenant_id=$1`, tenant)
	// Entities are not limited; the link to a node is all that would differ.
	mustExec(ctx, t, store, `UPDATE entities SET hierarchy_node_id=NULL WHERE tenant_id=$1`, tenant)
	mustExec(ctx, t, store, `INSERT INTO hierarchy_nodes (id, tenant_id, workspace_id, schema_id, node_type_key, name, path, created_by)
		VALUES ($1::uuid,$2::uuid,$2::uuid,$2::uuid,$2::text,'Own project',$2::text||'/'||$1::text||'/','test')`, ownNode, tenant)
	mustExec(ctx, t, store, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, owner_node_id, created_by)
		VALUES ($1::uuid,$2::uuid,$2::uuid,$1::text,'Own board',$2::text,$3,'test')`, ownBoard, tenant, ownNode)
	mustExec(ctx, t, store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id)
		VALUES ($1,$2::uuid,$2::uuid,999,$2::text,'Own card',$2::text,1,$2::text,'test',$3)`, ownCard, tenant, ownBoard)

	// A rule whose problem names the hidden board.
	mustExec(ctx, t, store, `UPDATE automation_definitions SET trigger=jsonb_build_object('type','wip_limit_exceeded','config',jsonb_build_object('board_id',$1::text))
		WHERE tenant_id::text=$1`, tenant)

	limit := func(on bool) {
		mustExec(ctx, t, store, `UPDATE tenants SET limit_reading=$2 WHERE id=$1`, tenant, on)
	}
	answers := func() map[string]string {
		t.Setenv("MCP_HTTP_ADDR", freeAddr(t))
		url, log := runServer(ctx, t, bin) // a new process has no cached counts
		limit(true)
		if len(apppolicy.PendingReadPaths) > 0 {
			waitFor(t, 5*time.Second, "the server to notice the setting", func() bool {
				return strings.Contains(log.String(), "reading is limited before every read path applies it")
			})
		}
		defer limit(false)
		return readEverything(ctx, t, url, "http://"+os.Getenv("MCP_HTTP_ADDR")+"/mcp", tenant)
	}
	with := answers()
	for _, query := range []string{
		`DELETE FROM agent_event_deliveries WHERE tenant_id=$1`,
		`DELETE FROM notifications WHERE tenant_id=$1`,
		`DELETE FROM audit_events WHERE tenant_id=$1`,
		`DELETE FROM domain_events WHERE tenant_id=$1::uuid`,
		`DELETE FROM agent_executions WHERE tenant_id=$1`,
		`DELETE FROM workflow_transition_history WHERE tenant_id=$1`,
		`DELETE FROM card_templates WHERE tenant_id=$1`,
		`DELETE FROM tag_bindings WHERE tenant_id=$1`,
		`DELETE FROM automation_runs WHERE tenant_id=$1`,
		`DELETE FROM email_deliveries WHERE tenant_id=$1`,
		`UPDATE agent_presence SET task_ids='[]' WHERE tenant_id=$1`,
	} {
		mustExec(ctx, t, store, query, tenant)
	}
	mustExec(ctx, t, store, `DELETE FROM tasks WHERE tenant_id=$1 AND id<>$2`, tenant, ownCard)
	mustExec(ctx, t, store, `DELETE FROM board_definitions WHERE tenant_id=$1 AND id<>$2`, tenant, ownBoard)
	mustExec(ctx, t, store, `DELETE FROM hierarchy_nodes WHERE tenant_id=$1 AND id<>$2`, tenant, ownNode)
	without := answers()

	class := map[string]string{}
	classify := func(name string, paths []string) {
		for _, path := range paths {
			if class[path] != "" {
				t.Errorf("%s is classified twice", path)
			}
			class[path] = name
		}
	}
	classify("pending", apppolicy.PendingReadPaths)
	classify("covered", coveredReadPaths)
	for reason, paths := range exemptReadPaths {
		classify(reason, paths)
	}
	for _, path := range slices.Sorted(maps.Keys(with)) {
		same := with[path] == without[path]
		switch {
		case class[path] == "":
			t.Errorf("%s is not classified; same answer = %v", path, same)
		case with[path] == notCalled:
		case (class[path] == "pending") == same:
			from := 0 // show where they part
			for from < min(len(with[path]), len(without[path])) && with[path][from] == without[path][from] {
				from++
			}
			from = max(0, from-150)
			t.Errorf("%s (%s): same answer = %v\n  with    %.400s\n  without %.400s", path, class[path], same, with[path][from:], without[path][from:])
		}
	}
	for path := range class {
		if _, ok := with[path]; !ok && !strings.HasPrefix(path, "worker: ") {
			t.Errorf("%s is classified but does not exist", path)
		}
	}

	// A process does not start with the setting on while paths are pending.
	limit(true)
	defer limit(false)
	cmd, log := serverCommand(ctx, t, bin, freeAddr(t))
	started := make(chan error, 1)
	go func() { started <- cmd.Run() }()
	select {
	case err := <-started:
		if len(apppolicy.PendingReadPaths) > 0 && (err == nil || !strings.Contains(log.String(), "set limit_reading to false")) {
			t.Errorf("server ended with %v: %s", err, log)
		}
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		if len(apppolicy.PendingReadPaths) > 0 {
			t.Error("the server runs with limit_reading on although read paths are pending")
		}
	}
}

// notCalled marks a path that is listed but not requested: streams stay open,
// and tools that change something would change the fixture.
const notCalled = "not called"

var (
	getRoute     = regexp.MustCompile(`(?:api\.HandleFunc\("GET |mux\.HandleFunc\("GET /api/v1)(/[^"]*)"`)
	pathVariable = regexp.MustCompile(`\{[^}]*\}`)
	moments      = regexp.MustCompile(`\d{4}-\d\d-\d\dT[0-9:.]+(Z|[+-]\d\d:\d\d)`)
	readingTool  = regexp.MustCompile(`^(get|list|search)_`)
)

// readEverything calls all read paths as the identity whose id, like that of
// everything it may not see, is the tenant's.
func readEverything(ctx context.Context, t *testing.T, url, mcpURL, tenant string) map[string]string {
	t.Helper()
	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: tenant, authx.ClaimTenant: tenant, authx.ClaimType: "agent"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, target string, body []byte) string {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		return resp.Status + " " + moments.ReplaceAllString(string(raw), "<time>")
	}
	out := map[string]string{}

	files, err := filepath.Glob("../../internal/transport/http/*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		for _, match := range getRoute.FindAllStringSubmatch(string(source), -1) {
			route := "GET " + match[1]
			if strings.HasSuffix(route, "/stream") || route == "GET /ws" {
				out[route] = notCalled
				continue
			}
			path := pathVariable.ReplaceAllString(strings.TrimPrefix(route, "GET "), tenant)
			out[route] = send(http.MethodGet, url+"/api/v1"+path+"?workspace_id="+tenant+"&subscription_id="+tenant+"&identity_id="+tenant+"&target_type=task&target_id="+tenant+"&q="+tenant[:8], nil)
		}
	}
	if len(out) < 100 {
		t.Fatalf("found %d GET routes", len(out))
	}

	rpc := func(method string, params any) string {
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		return send(http.MethodPost, mcpURL, body)
	}
	list := func(method string) (result struct {
		Tools []struct {
			Name        string
			InputSchema struct {
				Properties map[string]struct{ Type string }
				Required   []string
			}
		}
		Resources         []struct{ URI string }
		ResourceTemplates []struct{ URITemplate string }
	}) {
		answer := rpc(method, map[string]any{})
		var envelope struct{ Result json.RawMessage }
		if err := json.Unmarshal([]byte(answer[strings.Index(answer, "{"):]), &envelope); err != nil {
			t.Fatalf("%s: %v in %.300s", method, err, answer)
		}
		if err := json.Unmarshal(envelope.Result, &result); err != nil {
			t.Fatalf("%s: %v in %.300s", method, err, answer)
		}
		return result
	}
	for _, tool := range list("tools/list").Tools {
		if !readingTool.MatchString(tool.Name) {
			out["tool "+tool.Name] = notCalled
			continue
		}
		args := map[string]any{}
		for name, property := range tool.InputSchema.Properties {
			switch {
			case property.Type != "string":
			case strings.HasSuffix(name, "_id"), name == "id":
				args[name] = tenant
			case name == "query":
				args[name] = tenant[:8]
			case slices.Contains(tool.InputSchema.Required, name):
				args[name] = tenant
			}
		}
		out["tool "+tool.Name] = rpc("tools/call", map[string]any{"name": tool.Name, "arguments": args})
	}
	for _, resource := range list("resources/list").Resources {
		out["resource "+resource.URI] = rpc("resources/read", map[string]any{"uri": resource.URI})
	}
	for _, template := range list("resources/templates/list").ResourceTemplates {
		out["resource "+template.URITemplate] = rpc("resources/read", map[string]any{"uri": pathVariable.ReplaceAllString(template.URITemplate, tenant)})
	}
	return out
}

func deleteTenant(t *testing.T, store *postgres.Store, tenant string) {
	t.Helper()
	ctx := context.Background()
	for _, table := range strings.Split(scalar[string](ctx, t, store, `SELECT string_agg(table_name, ' ') FROM information_schema.columns c
		JOIN information_schema.tables USING (table_schema, table_name)
		WHERE table_schema='public' AND table_type='BASE TABLE' AND column_name='tenant_id'`), " ") {
		mustExec(ctx, t, store, `DELETE FROM `+table+` WHERE tenant_id::text=$1`, tenant)
	}
	mustExec(ctx, t, store, `DELETE FROM tenants WHERE id=$1`, tenant)
}
