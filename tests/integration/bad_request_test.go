package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appboard "github.com/kanbanos/platform/internal/application/board"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

// badRequestAPI serves the catalogue, milestone and board routes on the real
// database. The returned call reports the status, the data and the error text.
func badRequestAPI(ctx context.Context, t *testing.T, store *postgres.Store) func(method, path, body string) (int, map[string]any, string) {
	t.Helper()
	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	tasks := apptask.NewService(postgres.NewTaskRepo(store), nil,
		apptask.NewTaskTypeService(postgres.NewTaskTypeRepo(store), policies), policies, postgres.NewOutboxPublisher(store), store, nil)
	h := httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger: quietLogger(), Tasks: tasks,
		Boards: appboard.NewService(postgres.NewBoardRepo(store), tasks, appworkflow.NewService(postgres.NewWorkflowRepo(store)), policies),
	}).Handler()
	tok := seededToken(t)
	return func(method, path, body string) (int, map[string]any, string) {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, method, "/api/v1"+path, bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out struct {
			Data json.RawMessage `json:"data"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		data := map[string]any{}
		_ = json.Unmarshal(out.Data, &data)
		message := ""
		if e, ok := data["error"].(map[string]any); ok {
			message, _ = e["message"].(string)
		}
		return rec.Code, data, message
	}
}

func TestBadRequestsGetAClearClientError(t *testing.T) {
	ctx, store := requireDatabase(t)
	call := badRequestAPI(ctx, t, store)
	ws := id.NewID() // everything created below goes with it
	mustExec(ctx, t, store, `INSERT INTO workspaces (id, tenant_id, slug, name) VALUES ($1::uuid,$2,$1::text,'Bad requests')`, ws, seedTenantID)
	otherTenant, otherWS := id.NewID(), id.NewID()
	mustExec(ctx, t, store, `INSERT INTO tenants (id, name, slug) VALUES ($1::uuid,'bad requests',$1::text)`, otherTenant)
	mustExec(ctx, t, store, `INSERT INTO workspaces (id, tenant_id, slug, name) VALUES ($1::uuid,$2,$1::text,'Foreign')`, otherWS, otherTenant)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM workspaces WHERE id = ANY($1::uuid[])`, []string{ws, otherWS})
		_, _ = store.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, otherTenant)
	})
	body := func(workspace, name string) string {
		return `{"workspace_id":"` + workspace + `","key":"` + name + `","name":"` + name + `","type_key":"task","priority":"medium"}`
	}
	ids := map[string]string{} // the second of two records of each kind
	kinds := []string{"components", "versions", "milestones", "card-templates"}
	for _, kind := range kinds {
		for _, name := range []string{"first", "second"} {
			code, data, message := call(http.MethodPost, "/"+kind, body(ws, name))
			if code != http.StatusCreated {
				t.Fatalf("create %s: %d %s", kind, code, message)
			}
			ids[kind] = data["id"].(string)
		}
	}
	_, view, _ := call(http.MethodPost, "/views", `{"name":"Mine"}`)
	viewID, _ := view["id"].(string)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM board_views WHERE id=$1`, viewID) })

	type request struct {
		name, method, path, body string
		want                     int
		message                  string // part of the error
	}
	var cases []request
	for _, kind := range kinds {
		cases = append(cases,
			request{"create a duplicate in " + kind, http.MethodPost, "/" + kind, body(ws, "first"), 409, "already exists in the workspace"},
			request{"unknown workspace in " + kind, http.MethodPost, "/" + kind, body(id.NewID(), "new"), 400, "workspace_id"},
			request{"another tenant's workspace in " + kind, http.MethodPost, "/" + kind, body(otherWS, "new"), 400, "workspace_id"},
			request{"no workspace in " + kind, http.MethodPost, "/" + kind, body("", "new"), 400, "workspace_id is required"},
			request{"malformed workspace in the list of " + kind, http.MethodGet, "/" + kind + "?workspace_id=x", "", 400, "not a valid UUID"},
			request{"malformed id in " + kind, http.MethodPut, "/" + kind + "/not-a-uuid", body(ws, "new"), 400, "not a valid UUID"},
			request{"unknown id in " + kind, http.MethodPut, "/" + kind + "/" + id.NewID(), body(ws, "new"), 404, "not found"},
		)
		if kind != "components" { // its key cannot change and its name may repeat
			cases = append(cases, request{"rename to a duplicate in " + kind, http.MethodPut, "/" + kind + "/" + ids[kind], body(ws, "first"), 409, "already exists in the workspace"})
		}
		if kind != "card-templates" { // without a workspace it lists the tenant's
			cases = append(cases, request{"list " + kind + " without a workspace", http.MethodGet, "/" + kind, "", 400, "workspace_id is required"})
		}
	}
	milestone := "/milestones/" + ids["milestones"]
	cases = append(cases,
		request{"malformed milestone", http.MethodGet, "/milestones/not-a-uuid", "", 400, "not a valid UUID"},
		request{"release notes of a malformed milestone", http.MethodGet, "/milestones/not-a-uuid/release-notes", "", 400, "not a valid UUID"},
		request{"delete a malformed milestone", http.MethodDelete, "/milestones/not-a-uuid", "", 400, "not a valid UUID"},
		request{"add a malformed card", http.MethodPut, milestone + "/tasks/not-a-uuid", "", 400, "not a valid UUID"},
		request{"remove a malformed card", http.MethodDelete, milestone + "/tasks/not-a-uuid", "", 400, "not a valid UUID"},
		request{"remove an unknown card", http.MethodDelete, milestone + "/tasks/" + id.NewID(), "", 404, "is not in milestone"},
		request{"save a view with an unknown type", http.MethodPost, "/views", `{"name":"x","view_type":"timeline"}`, 400, "view_type must be"},
		request{"save a view with a list as config", http.MethodPost, "/views", `{"name":"x","config":[1]}`, 400, "config must be a JSON object"},
		request{"save a view with null as config", http.MethodPost, "/views", `{"name":"x","config":null}`, 400, "config must be a JSON object"},
		request{"change a view's config to null", http.MethodPut, "/views/" + viewID, `{"config":null}`, 400, "config must be a JSON object"},
		request{"save a view on an unknown board", http.MethodPost, "/views", `{"name":"x","board_id":"` + id.NewID() + `"}`, 400, "board_id"},
		request{"change a view to an unknown type", http.MethodPut, "/views/" + viewID, `{"view_type":"timeline"}`, 400, "view_type must be"},
		request{"list the views of a malformed board", http.MethodGet, "/views?board_id=x", "", 400, "not a valid UUID"},
	)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, message := call(tc.method, tc.path, tc.body)
			if code != tc.want || !strings.Contains(message, tc.message) {
				t.Errorf("%s %s = %d %q, want %d with %q", tc.method, tc.path, code, message, tc.want, tc.message)
			}
			if strings.Contains(message, "SQLSTATE") {
				t.Errorf("the message shows a database error: %q", message)
			}
		})
	}

	// The web app names its board views "board".
	if code, data, message := call(http.MethodPut, "/views/"+viewID, `{"view_type":"board"}`); code != 200 || data["view_type"] != "kanban" {
		t.Errorf("view_type board = %d %v %s, want a kanban view", code, data["view_type"], message)
	}
}

func TestRemovingACardFromTheWrongMilestoneChangesNothing(t *testing.T) {
	ctx, store := requireDatabase(t)
	call := badRequestAPI(ctx, t, store)
	_, cards := fixtureBoard(t, ctx, store, 1)
	var milestones []string
	for _, name := range []string{"right ", "wrong "} {
		code, data, message := call(http.MethodPost, "/milestones", `{"workspace_id":"`+seedWorkspaceID+`","name":"`+name+id.NewID()+`"}`)
		if code != http.StatusCreated {
			t.Fatalf("create milestone: %d %s", code, message)
		}
		milestones = append(milestones, data["id"].(string))
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM milestones WHERE id = ANY($1::uuid[])`, milestones)
	})
	path := func(milestone string) string { return "/milestones/" + milestone + "/tasks/" + cards[0] }
	if code, _, message := call(http.MethodPut, path(milestones[0]), ""); code != 200 {
		t.Fatalf("assign: %d %s", code, message)
	}
	state := func() string {
		return scalar[string](ctx, t, store, `SELECT concat(milestone_id, ' v', version) FROM tasks WHERE id=$1`, cards[0])
	}
	before := state()
	if code, _, message := call(http.MethodDelete, path(milestones[1]), ""); code != http.StatusNotFound {
		t.Errorf("remove from the wrong milestone = %d %s, want 404", code, message)
	}
	if after := state(); after != before {
		t.Errorf("card = %q, was %q", after, before)
	}
	if code, data, message := call(http.MethodDelete, path(milestones[0]), ""); code != 200 || data["milestone_id"] != nil {
		t.Errorf("remove from its milestone = %d %v %s", code, data["milestone_id"], message)
	}
}

// Every board can be exported and imported again, and its import again.
func TestExportedBoardsImportAgain(t *testing.T) {
	ctx, store := requireDatabase(t)
	call := badRequestAPI(ctx, t, store)
	boardID, _ := fixtureBoard(t, ctx, store, 0) // its key has dashes
	mustExec(ctx, t, store, `UPDATE board_definitions SET columns =
		(SELECT columns FROM board_definitions WHERE key='eng-kanban' AND tenant_id=$2) WHERE id=$1`, boardID, seedTenantID)
	// Rows as earlier versions could store them.
	mustExec(ctx, t, store, `INSERT INTO board_views (id, tenant_id, board_id, owner_id, name, view_type, config) VALUES
		(gen_random_uuid(),$1,$2,$3,'from the web','board','{"version":1}'),
		(gen_random_uuid(),$1,$2,$3,'untyped','','{}'),
		(gen_random_uuid(),$1,$2,$3,'other type','timeline','[1]'),
		(gen_random_uuid(),$1,$2,$3,'null config','table','null'),
		(gen_random_uuid(),$1,$2,$3,$4,'table','{}')`, seedTenantID, boardID, seedHumanID, strings.Repeat("n", 120)+" (imported 1)")
	seeded := scalar[string](ctx, t, store, `SELECT id::text FROM board_definitions WHERE key='eng-kanban' AND tenant_id=$1`, seedTenantID)
	var imported []string
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM board_definitions WHERE id = ANY($1::uuid[])`, imported)
	})
	for name, start := range map[string]string{"seeded": seeded, "dashes and old views": boardID} {
		t.Run(name, func(t *testing.T) {
			source := start
			for round := range 3 {
				code, doc, message := call(http.MethodGet, "/boards/"+source+"/export", "")
				if code != 200 {
					t.Fatalf("export %d: %d %s", round, code, message)
				}
				body, _ := json.Marshal(map[string]any{"workspace_id": seedWorkspaceID, "document": doc})
				code, result, message := call(http.MethodPost, "/boards/import", string(body))
				if code != 200 {
					t.Fatalf("import %d of %v: %d %s", round, doc["board"].(map[string]any)["key"], code, message)
				}
				source = result["board_id"].(string)
				imported = append(imported, source)
				if n, views := scalar[int](ctx, t, store, `SELECT count(*)::int FROM board_views WHERE board_id=$1 AND view_type IN ('kanban','table')`, source), len(doc["saved_views"].([]any)); n != views {
					t.Errorf("round %d: %d views imported, want %d", round, n, views)
				}
			}
			key := scalar[string](ctx, t, store, `SELECT key FROM board_definitions WHERE id=$1`, source)
			if strings.Count(key, "-import-") != 1 || len(key) > 64 {
				t.Errorf("key after three imports = %q", key)
			}
		})
	}
}

func TestFailedBoardImportLeavesNothing(t *testing.T) {
	ctx, store := requireDatabase(t)
	call := badRequestAPI(ctx, t, store)
	// The database refuses the second view, after the board and the first.
	mustExec(ctx, t, store, `ALTER TABLE board_views ADD CONSTRAINT import_probe CHECK (name <> 'refused')`)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `ALTER TABLE board_views DROP CONSTRAINT import_probe`)
		_, _ = store.Exec(context.Background(), `DELETE FROM board_definitions WHERE key='half_import'`)
	})
	seeded := scalar[string](ctx, t, store, `SELECT id::text FROM board_definitions WHERE key='eng-kanban' AND tenant_id=$1`, seedTenantID)
	_, doc, _ := call(http.MethodGet, "/boards/"+seeded+"/export", "")
	doc["board"].(map[string]any)["key"] = "half_import"
	doc["saved_views"] = []any{map[string]any{"name": "accepted"}, map[string]any{"name": "refused"}}
	body, _ := json.Marshal(map[string]any{"workspace_id": seedWorkspaceID, "document": doc})
	if code, _, _ := call(http.MethodPost, "/boards/import", string(body)); code < 400 {
		t.Fatalf("import = %d, want a failure", code)
	}
	if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM board_definitions WHERE key='half_import'`); n != 0 {
		t.Errorf("a failed import left %d board(s)", n)
	}
}

// A replaced board gets everything that was checked, and nothing that would
// lose its cards or its owner.
func TestReplacingABoardStoresTheDocument(t *testing.T) {
	ctx, store := requireDatabase(t)
	call := badRequestAPI(ctx, t, store)
	flow := "replace_" + strings.ReplaceAll(id.NewID(), "-", "")
	mustExec(ctx, t, store, `INSERT INTO workflow_definitions (id, tenant_id, key, version, document, published_by)
		SELECT gen_random_uuid(), tenant_id, $2, 1, document, 'test' FROM workflow_definitions WHERE tenant_id=$1 AND key='software_dev' AND version=1`, seedTenantID, flow)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM workflow_definitions WHERE key=$1`, flow)
	})
	node := scalar[string](ctx, t, store, `SELECT id::text FROM hierarchy_nodes WHERE workspace_id=$1 ORDER BY id LIMIT 1`, seedWorkspaceID)
	replace := func(boardID string, changes map[string]any) (int, map[string]any, string) {
		t.Helper()
		_, doc, _ := call(http.MethodGet, "/boards/"+boardID+"/export", "")
		board := doc["board"].(map[string]any)
		for field, value := range changes {
			board[field] = value
		}
		body, _ := json.Marshal(map[string]any{"workspace_id": seedWorkspaceID, "conflict": "replace", "document": doc})
		return call(http.MethodPost, "/boards/import", string(body))
	}
	stored := func(boardID string) string {
		t.Helper()
		return scalar[string](ctx, t, store, `SELECT concat_ws(' ', name, type_key, workflow_key, default_view, allowed_views::text, owner_node_id)
			FROM board_definitions WHERE id=$1`, boardID)
	}

	empty, _ := fixtureBoard(t, ctx, store, 0)
	if code, _, message := replace(empty, map[string]any{"name": "Replaced", "type_key": "scrum", "workflow_key": flow,
		"default_view": "table", "allowed_views": []string{"table"}, "owner_node_id": node}); code != 200 {
		t.Fatalf("replace an empty board = %d %s", code, message)
	}
	want := `Replaced scrum ` + flow + ` table ["table"] ` + node
	if got := stored(empty); got != want {
		t.Errorf("replaced board = %q, want %q", got, want)
	}
	for name, owner := range map[string]any{"no owner": nil, "malformed owner": "node-1", "unknown owner": id.NewID()} {
		code, result, message := replace(empty, map[string]any{"owner_node_id": owner})
		if code != 200 || stored(empty) != want {
			t.Errorf("replace with %s = %d %s, board = %q, want %q", name, code, message, stored(empty), want)
			continue
		}
		reason, _ := result["actions"].([]any)[0].(map[string]any)["reason"].(string)
		if noted := strings.Contains(reason, "left out"); noted != (owner != nil) {
			t.Errorf("replace with %s: reason = %q", name, reason)
		}
	}

	used, _ := fixtureBoard(t, ctx, store, 1)
	before := stored(used)
	if code, _, message := replace(used, map[string]any{"name": "Lost cards", "workflow_key": flow}); code != 409 || !strings.Contains(message, "has cards") {
		t.Errorf("another workflow for a board with cards = %d %q, want 409", code, message)
	}
	if got := stored(used); got != before {
		t.Errorf("refused import changed the board to %q, was %q", got, before)
	}
	if code, _, message := replace(used, map[string]any{"name": "Same workflow"}); code != 200 || !strings.HasPrefix(stored(used), "Same workflow ") {
		t.Errorf("the same workflow for a board with cards = %d %s", code, message)
	}
}

// A statement that fails is not a missing record.
func TestFailedBoardWritesAreNotReportedAsMissing(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewBoardRepo(store)
	for name, err := range map[string]error{
		"update board":  repo.UpdateDefinition(ctx, &dboard.BoardDefinition{ID: "x", TenantID: seedTenantID}),
		"archive board": repo.ArchiveDefinition(ctx, seedTenantID, "x"),
		"update view":   repo.UpdateView(ctx, &dboard.SavedView{ID: "x", TenantID: seedTenantID}),
		"delete view":   repo.DeleteView(ctx, seedTenantID, "x"),
	} {
		if !apperrors.Is(err, apperrors.CodeValidation) {
			t.Errorf("%s with a malformed id = %v, want a validation error", name, err)
		}
	}
}
