package integration

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	appboard "github.com/kanbanos/platform/internal/application/board"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

// TestBoardUpdateKeepsWhatIsLeftOut saves a board with every setting in use
// over HTTP: a field that is not sent stays, one sent empty is cleared.
func TestBoardUpdateKeepsWhatIsLeftOut(t *testing.T) {
	ctx, store := requireDatabase(t)
	boardID, _ := fixtureBoard(t, ctx, store, 0)
	mustExec(ctx, t, store, `UPDATE board_definitions SET description='Platform work', filters='{"tag":"core"}', icon='rocket', color='#123456',
		task_types='["task","bug"]', card_fields='["due_date","tags"]', default_view='list', allowed_views='["kanban","list"]',
		columns='[{"key":"backlog","label":"Backlog","state_keys":["backlog"],"position":0,"description":"Not started","collapsed_by_default":true}]',
		swimlanes='{"mode":"custom_field","field_key":"team","sort_order":"desc"}',
		wip='{"board_level":12,"behavior":"block","notify":true}' WHERE id=$1::uuid`, boardID)
	handler := httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger: quietLogger(),
		Boards: appboard.NewService(postgres.NewBoardRepo(store), nil, transferWorkflowSource{},
			apppolicy.NewService(postgres.NewPolicyRepo(store))),
	}).Handler()
	token := seededToken(t)
	call := func(method, body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequestWithContext(context.Background(), method, "/api/v1/boards/"+boardID, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var out struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v (%s)", method, err, rec.Body)
		}
		return rec.Code, out.Data
	}
	// save sends body and expects exactly the given fields to change.
	save := func(name, body string, changed map[string]any) {
		t.Helper()
		_, want := call(http.MethodGet, "")
		if len(changed) > 0 {
			want["version"] = want["version"].(float64) + 1
		}
		for field, value := range changed {
			if want[field] = value; value == nil {
				delete(want, field)
			}
		}
		if status, answer := call(http.MethodPut, body); status != http.StatusOK {
			t.Errorf("%s: PUT = %d %v", name, status, answer)
			return
		}
		_, got := call(http.MethodGet, "")
		if len(changed) > 0 {
			delete(got, "updated_at")
			delete(want, "updated_at")
		}
		fields := maps.Clone(want)
		maps.Copy(fields, got)
		for field := range fields {
			if !reflect.DeepEqual(got[field], want[field]) {
				t.Errorf("%s: %s = %v, want %v", name, field, got[field], want[field])
			}
		}
	}

	_, stored := call(http.MethodGet, "")
	whole, _ := json.Marshal(stored)
	save("the board as it was read", string(whole), nil)
	save("nothing", `{}`, nil)
	save("name", `{"name":"Renamed"}`, map[string]any{"name": "Renamed"})
	save("one swimlane and one WIP option", `{"swimlanes":{"mode":"assignee"},"wip":{"behavior":"warn"}}`, map[string]any{
		"swimlanes": map[string]any{"mode": "assignee", "field_key": "team", "sort_order": "desc"},
		"wip":       map[string]any{"board_level": 12.0, "behavior": "warn", "notify": true},
	})
	save("default view", `{"default_view":"kanban"}`, map[string]any{"default_view": "kanban"})
	save("workflow of a board without cards", `{"workflow_key":"other"}`, map[string]any{"workflow_key": "other"})
	save("empty values", `{"description":"","icon":"","color":"","task_types":[],"card_fields":[],"wip":{"board_level":null,"notify":false}}`,
		map[string]any{"description": nil, "icon": nil, "color": nil, "task_types": nil, "card_fields": nil,
			"wip": map[string]any{"behavior": "warn", "notify": false}})

	refused := func(name, body string, want int) {
		t.Helper()
		_, before := call(http.MethodGet, "")
		if status, answer := call(http.MethodPut, body); status != want {
			t.Errorf("%s: PUT = %d %v, want %d", name, status, answer, want)
		}
		if _, after := call(http.MethodGet, ""); !reflect.DeepEqual(after, before) {
			t.Errorf("%s: the refused save changed the board to %v", name, after)
		}
	}
	refused("empty name", `{"name":""}`, http.StatusBadRequest)
	refused("view that the board does not allow", `{"default_view":"calendar"}`, http.StatusBadRequest)
	mustExec(ctx, t, store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id)
		VALUES (gen_random_uuid(), $1, $2, -397, 'task', 'On the board', 'other', 1, 'backlog', $3, $4::uuid)`,
		seedTenantID, seedWorkspaceID, seedHumanID, boardID)
	t.Cleanup(func() {
		mustExec(context.Background(), t, store, `DELETE FROM tasks WHERE board_id=$1::uuid`, boardID)
	})
	refused("workflow of a board with cards", `{"workflow_key":"software_dev"}`, http.StatusConflict)
}
