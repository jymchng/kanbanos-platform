package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
)

// place is one record of each kind that a request can name.
type place struct{ workspace, node, board, task string }

func newPlace(ctx context.Context, t *testing.T, store *postgres.Store, tenantID string) place {
	t.Helper()
	p := place{id.NewID(), id.NewID(), id.NewID(), id.NewID()}
	mustExec(ctx, t, store, `INSERT INTO workspaces (id, tenant_id, slug, name) VALUES ($1::uuid,$2,$1::text,'References')`, p.workspace, tenantID)
	t.Cleanup(func() { // takes everything below with it
		_, _ = store.Exec(context.Background(), `DELETE FROM workspaces WHERE id=$1`, p.workspace)
	})
	mustExec(ctx, t, store, `INSERT INTO hierarchy_nodes (id, tenant_id, workspace_id, schema_id, node_type_key, name, path, created_by)
		SELECT $1::uuid, $2, $3, $4, node_type_key, 'References', '/' || $1::text || '/', 'test' FROM hierarchy_nodes WHERE id=$5`,
		p.node, tenantID, p.workspace, seedSchemaID, projectNode)
	mustExec(ctx, t, store, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
		VALUES ($1::uuid,$2,$3,$1::text,'References','software_dev','test')`, p.board, tenantID, p.workspace)
	mustExec(ctx, t, store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id)
		VALUES ($1,$2,$3,999999,'task','References','software_dev',1,'backlog','test',$4)`, p.task, tenantID, p.workspace, p.board)
	return p
}

// TestRequestsCannotNameAnotherTenantsRecords sends every write that takes a
// workspace, board or node id (and the task filter beside them) with the id of
// a record that does not exist, one of another tenant, and one of its own.
func TestRequestsCannotNameAnotherTenantsRecords(t *testing.T) {
	ctx, store := requireDatabase(t)
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mcpAddr := probe.Addr().String()
	_ = probe.Close()
	t.Setenv("MCP_HTTP_ENABLED", "true")
	t.Setenv("MCP_HTTP_ADDR", mcpAddr)
	url := startServer(ctx, t)

	otherTenant := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO tenants (id, name, slug) VALUES ($1::uuid,'references',$1::text)`, otherTenant)
	person := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, username, display_name) VALUES ($1::uuid,$2,'human',$1::text,'References')`, person, seedTenantID)
	prefix := "ref_" + strings.ReplaceAll(id.NewID(), "-", "")[:8]
	t.Cleanup(func() {
		clean := context.Background()
		_, _ = store.Exec(clean, `DELETE FROM identities WHERE id=$1`, person)
		_, _ = store.Exec(clean, `DELETE FROM tenants WHERE id=$1`, otherTenant)
		for _, table := range []string{"automation_definitions", "configuration_definitions", "tags", "entity_type_definitions", "task_type_definitions"} {
			_, _ = store.Exec(clean, `DELETE FROM `+table+` WHERE key LIKE $1`, prefix+"%")
		}
		_, _ = store.Exec(clean, `DELETE FROM agent_event_subscriptions WHERE name LIKE $1`, prefix+"%")
	})
	own, foreign := newPlace(ctx, t, store, seedTenantID), newPlace(ctx, t, store, otherTenant)
	unknown := place{id.NewID(), id.NewID(), id.NewID(), id.NewID()}
	_, readOnly := requireDatabase(t, postgres.ReadOnly())
	before := foreignReferences(ctx, t, readOnly)

	token := seededToken(t)
	send := func(target, method, body string) (int, map[string]any) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewBufferString(body))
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
		out := map[string]any{}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s %s = %d %s", method, target, resp.StatusCode, raw)
		}
		return resp.StatusCode, out
	}
	// call returns whether the request succeeded, and the answer as text.
	call := func(method, path, body string) (bool, string) {
		t.Helper()
		if method == "MCP" {
			_, out := send("http://"+mcpAddr+"/mcp", http.MethodPost,
				`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+path+`","arguments":`+body+`}}`)
			answer, _ := json.Marshal(out)
			return out["error"] == nil, string(answer)
		}
		code, out := send(url+"/api/v1"+path, method, body)
		answer, _ := json.Marshal(out["data"])
		return code < 300, http.StatusText(code) + " " + string(answer)
	}
	created := func(path, body string) string {
		t.Helper()
		code, out := send(url+"/api/v1"+path, http.MethodPost, body)
		data, _ := out["data"].(map[string]any)
		created, _ := data["id"].(string)
		if created == "" {
			t.Fatalf("POST %s = %d %v", path, code, out)
		}
		return created
	}

	const (
		stale   = `"trigger":{"type":"task_stale","config":{"threshold":"1h","board_id":"$board"}},"actions":[{"type":"add_tag","config":{"tag_key":"x"}}]`
		routing = `"trigger":{"type":"task_assigned"},"actions":[{"type":"add_tag","config":{"tag_key":"x"}}],"execution_policy":{"alert_routing":[{"board_id":"$board","recipients":["` + seedHumanID + `"]}]}`
		column  = `"workflow_key":"software_dev","columns":[{"key":"todo","label":"To do","state_keys":["backlog"]}]`
		task    = `"type_key":"task","title":"References","priority":"medium"`
	)
	fill := strings.NewReplacer("$board", own.board)
	rule := created("/automations", `{"key":"`+prefix+`_rule","name":"Rule",`+fill.Replace(stale)+`}`)
	subscription := created("/agent/subscriptions", `{"name":"`+prefix+`"}`)
	template := created("/card-templates", `{"workspace_id":"`+own.workspace+`","name":"Template","type_key":"task","priority":"medium"}`)

	created("/tags", `{"key":"`+prefix+`_tag","name":"Tag"}`)
	created("/entity-types", `{"key":"`+prefix+`_type","name":"Type"}`)

	// $workspace, $board, $node and $task are the ids under test; ids that only
	// have to be right are written out. $key is new for every request.
	ws := `"workspace_id":"` + own.workspace + `"`
	for _, tc := range []struct{ name, method, path, body string }{
		{"membership workspace", "POST", "/memberships", `{"identity_id":"` + person + `","workspace_id":"$workspace","resource_type":"tenant","role_keys":["viewer"]}`},
		{"membership on a workspace", "POST", "/memberships", `{"identity_id":"` + person + `","resource_type":"workspace","resource_id":"$workspace","role_keys":["viewer"]}`},
		{"membership on a node", "POST", "/memberships", `{"identity_id":"` + person + `","resource_type":"hierarchy_node","resource_id":"$node","role_keys":["viewer"]}`},
		{"membership on a board", "POST", "/memberships", `{"identity_id":"` + person + `","resource_type":"board","resource_id":"$board","role_keys":["viewer"]}`},
		{"configuration workspace", "POST", "/configurations", `{"domain":"template","key":"$key","name":"C","document":{"a":1},"workspace_id":"$workspace"}`},
		{"configuration for a workspace", "POST", "/configurations", `{"domain":"template","key":"$key","name":"C","document":{"a":1},"scope_type":"workspace","scope_id":"$workspace"}`},
		{"configuration for a node", "POST", "/configurations", `{"domain":"template","key":"$key","name":"C","document":{"a":1},"scope_type":"hierarchy_node","scope_id":"$node"}`},
		{"configuration for a board", "POST", "/configurations", `{"domain":"template","key":"$key","name":"C","document":{"a":1},"scope_type":"board","scope_id":"$board"}`},
		{"node workspace", "POST", "/hierarchy-nodes", `{"workspace_id":"$workspace","schema_id":"` + seedSchemaID + `","node_type_key":"federation","name":"N"}`},
		{"node parent", "POST", "/hierarchy-nodes", `{` + ws + `,"schema_id":"` + seedSchemaID + `","node_type_key":"board","name":"N","parent_id":"$node"}`},
		{"board workspace", "POST", "/boards", `{"workspace_id":"$workspace","key":"$key","name":"B",` + column + `}`},
		{"board owner node", "POST", "/boards", `{` + ws + `,"key":"$key","name":"B","owner_node_id":"$node",` + column + `}`},
		{"imported board workspace", "POST", "/boards/import", `{"workspace_id":"$workspace","document":{"format":"kanbanos.board","format_version":2,"board":{"key":"$key","name":"B",` + column + `}}}`},
		{"cycle board", "POST", "/boards/$board/cycles", `{"name":"$key"}`},
		{"view board", "POST", "/views", `{"name":"$key","board_id":"$board"}`},
		{"task type workspace", "POST", "/task-types", `{"key":"$key","name":"T","workflow_key":"software_dev","workspace_id":"$workspace"}`},
		{"entity type workspace", "POST", "/entity-types", `{"key":"$key","name":"E","workspace_id":"$workspace"}`},
		{"tag workspace", "POST", "/tags", `{"key":"$key","name":"T","workspace_id":"$workspace"}`},
		{"tagged node", "POST", "/tags/bind", `{"tag_key":"` + prefix + `_tag","target_type":"hierarchy_node","target_id":"$node"}`},
		{"entity workspace", "POST", "/entities", `{"type_key":"` + prefix + `_type","title":"E","workspace_id":"$workspace"}`},
		{"entity node", "POST", "/entities", `{` + ws + `,"type_key":"` + prefix + `_type","title":"E","hierarchy_node_id":"$node"}`},
		{"milestone workspace", "POST", "/milestones", `{"workspace_id":"$workspace","name":"$key"}`},
		{"component workspace", "POST", "/components", `{"workspace_id":"$workspace","key":"$key","name":"$key"}`},
		{"version workspace", "POST", "/versions", `{"workspace_id":"$workspace","key":"$key","name":"$key"}`},
		{"card template workspace", "POST", "/card-templates", `{"workspace_id":"$workspace","name":"$key","type_key":"task","priority":"medium"}`},
		{"card template board", "POST", "/card-templates", `{` + ws + `,"name":"$key","type_key":"task","priority":"medium","board_id":"$board"}`},
		{"changed card template board", "PUT", "/card-templates/" + template, `{"name":"$key","type_key":"task","priority":"medium","board_id":"$board"}`},
		{"card board", "POST", "/tasks", `{` + ws + `,` + task + `,"board_id":"$board"}`},
		{"card node", "POST", "/tasks", `{` + ws + `,` + task + `,"node_id":"$node"}`},
		{"automation workspace", "POST", "/automations", `{"key":"$key","name":"A","workspace_id":"$workspace",` + strings.Replace(stale, `,"board_id":"$board"`, "", 1) + `}`},
		{"automation trigger board", "POST", "/automations", `{"key":"$key","name":"A",` + stale + `}`},
		{"automation alert route board", "POST", "/automations", `{"key":"$key","name":"A",` + routing + `}`},
		{"changed automation trigger board", "PUT", "/automations/" + rule, `{"name":"A",` + stale + `}`},
		{"changed automation alert route board", "PUT", "/automations/" + rule, `{"name":"A",` + routing + `}`},
		{"subscription board", "POST", "/agent/subscriptions", `{"name":"$key","board_id":"$board"}`},
		{"subscription task", "POST", "/agent/subscriptions", `{"name":"$key","task_id":"$task"}`},
		{"changed subscription board", "PATCH", "/agent/subscriptions/" + subscription, `{"board_id":"$board"}`},
		{"changed subscription task", "PATCH", "/agent/subscriptions/" + subscription, `{"task_id":"$task"}`},
		{"filed card board", "POST", "/agent/tasks", `{` + task + `,"kind":"cleanup","board_id":"$board"}`},
		{"MCP subscription board", "MCP", "create_agent_subscription", `{"name":"$key","board_id":"$board"}`},
		{"MCP subscription task", "MCP", "create_agent_subscription", `{"name":"$key","task_id":"$task"}`},
		{"MCP changed subscription board", "MCP", "update_agent_subscription", `{"subscription_id":"` + subscription + `","board_id":"$board"}`},
		{"MCP card board", "MCP", "create_task", `{` + ws + `,` + task + `,"board_id":"$board"}`},
		{"MCP filed card board", "MCP", "file_card", `{` + task + `,"kind":"cleanup","board_id":"$board"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ask := func(p place) (bool, string) {
				r := strings.NewReplacer("$workspace", p.workspace, "$board", p.board, "$node", p.node, "$task", p.task,
					"$key", prefix+"_"+strings.ReplaceAll(id.NewID(), "-", "")[:12])
				ok, answer := call(tc.method, r.Replace(tc.path), r.Replace(tc.body))
				// An answer may repeat the id it was given.
				return ok, strings.NewReplacer(p.workspace, "ID", p.board, "ID", p.node, "ID", p.task, "ID").Replace(answer)
			}
			ok, missing := ask(unknown)
			if ok {
				t.Errorf("an unknown id was accepted: %s", missing)
			}
			if strings.Contains(missing, "SQLSTATE") || strings.Contains(missing, "internal") {
				t.Errorf("an unknown id = %s, want a client error", missing)
			}
			ok, other := ask(foreign)
			if ok {
				t.Errorf("another tenant's id was accepted: %s", other)
			} else if other != missing {
				t.Errorf("another tenant's id = %s\nan unknown id       = %s\nwant the same answer", other, missing)
			}
			if ok, answer := ask(own); !ok {
				t.Errorf("the tenant's own id was refused: %s", answer)
			}
		})
	}

	// An empty parent or node means none, which must not skip the workspace.
	for path, body := range map[string]string{
		"/hierarchy-nodes": `{"workspace_id":"` + foreign.workspace + `","schema_id":"` + seedSchemaID + `","node_type_key":"federation","name":"N","parent_id":""}`,
		"/entities":        `{"workspace_id":"` + foreign.workspace + `","type_key":"` + prefix + `_type","title":"E","hierarchy_node_id":""}`,
	} {
		if ok, answer := call("POST", path, body); ok || !strings.HasPrefix(answer, "Bad Request") {
			t.Errorf("POST %s with an empty parent = %s, want a client error", path, answer)
		}
	}

	// The operators' query agrees that nothing was stored, and finds old rows.
	for row := range foreignReferences(ctx, t, readOnly) {
		if !before[row] {
			t.Errorf("stored a foreign reference: %s", row)
		}
	}
	mustExec(ctx, t, store, `UPDATE agent_event_subscriptions SET board_id=$2, task_id=$3 WHERE id=$1`, subscription, foreign.board, unknown.task)
	mustExec(ctx, t, store, `UPDATE automation_definitions SET workspace_id=$2,
		trigger=jsonb_build_object('type','task_stale','config',jsonb_build_object('board_id',$3::text)),
		execution_policy=jsonb_build_object('alert_routing',jsonb_build_array(jsonb_build_object('board_id',$3::text))) WHERE id=$1`, rule, foreign.workspace, foreign.board)
	found := foreignReferences(ctx, t, readOnly)
	for _, want := range []string{
		"agent_event_subscriptions.board_id " + subscription + " " + foreign.board + " another tenant",
		"agent_event_subscriptions.task_id " + subscription + " " + unknown.task + " nowhere",
		"automation_definitions.workspace_id " + rule + " " + foreign.workspace + " another tenant",
		"automation_definitions.trigger " + rule + " " + foreign.board + " another tenant",
		"automation_definitions.execution_policy " + rule + " " + foreign.board + " another tenant",
	} {
		if !found[want] {
			t.Errorf("the query does not list %q", want)
		}
	}
	// Such rows can still be edited.
	if ok, answer := call("PATCH", "/agent/subscriptions/"+subscription, `{"status":"paused"}`); !ok {
		t.Errorf("pause a subscription with an old filter: %s", answer)
	}
	if ok, answer := call("PUT", "/automations/"+rule, strings.ReplaceAll(`{"name":"Renamed",`+stale+`}`, "$board", foreign.board)); !ok {
		t.Errorf("rename a rule with an old board: %s", answer)
	}

	// A published configuration takes a new draft, which is a second version.
	configuration := "/configurations/" + created("/configurations", `{"domain":"template","key":"`+prefix+`_config","name":"C","document":{"a":1}}`)
	for _, step := range [][2]string{{"POST", "/publish"}, {"PUT", "/draft"}} { // the draft is a second version
		if ok, answer := call(step[0], configuration+step[1], `{"document":{"a":2}}`); !ok {
			t.Errorf("%s %s = %s", step[0], step[1], answer)
		}
	}
}

// foreignReferences runs the operators' query on a read-only connection.
func foreignReferences(ctx context.Context, t *testing.T, store *postgres.Store) map[string]bool {
	t.Helper()
	query, err := os.ReadFile(filepath.Join("..", "..", "scripts", "foreign-references.sql"))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, row := range strings.Split(scalar[string](ctx, t, store, `SELECT COALESCE(string_agg(concat_ws(' ', source, row_id, referenced_id, found_in), E'\n'), '')
		FROM (`+strings.TrimSuffix(strings.TrimSpace(string(query)), ";")+`) q`), "\n") {
		if row != "" {
			found[row] = true
		}
	}
	return found
}
