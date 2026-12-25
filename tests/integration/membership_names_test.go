package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	appboard "github.com/kanbanos/platform/internal/application/board"
	appidentity "github.com/kanbanos/platform/internal/application/identity"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	didentity "github.com/kanbanos/platform/internal/domain/identity"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

// TestMembershipNames covers what the access pages show instead of ids.
func TestMembershipNames(t *testing.T) {
	ctx, store := requireDatabase(t)
	policy := apppolicy.NewService(postgres.NewPolicyRepo(store))
	handler := httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger:     quietLogger(),
		Store:      store,
		Identities: appidentity.NewService(postgres.NewIdentityRepo(store), policy),
		Boards:     appboard.NewService(postgres.NewBoardRepo(store), nil, nil, policy),
	}).Handler()
	token := seededToken(t)
	get := func(path string, out any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1"+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}

	const workspace = "b0000000-0000-4000-8000-000000000001"
	person, node, board := id.NewID(), "d0000000-0000-4000-8000-000000000006", id.NewID()
	mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, username, display_name, status, created_at, updated_at)
		VALUES ($1, $2, 'human', $3, 'Named', 'active', now(), now())`, person, seedTenantID, "card411-"+person[:8])
	mustExec(ctx, t, store, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by, archived_at)
		VALUES ($1, $2, $3, $4, 'Old 100% board', 'software_dev', 'test', now())`, board, seedTenantID, workspace, "card411_"+board[:8])
	// The query "100% b" must not match this one: "%" is not a wildcard.
	decoy := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
		VALUES ($1, $2, $3, $4, 'Old 1000 board', 'software_dev', 'test')`, decoy, seedTenantID, workspace, "card411_"+decoy[:8])
	// Old data: a node whose parent is in another workspace.
	otherWorkspace, foreignParent, misplaced := id.NewID(), id.NewID(), id.NewID()
	mustExec(ctx, t, store, `INSERT INTO workspaces (id, tenant_id, slug, name) VALUES ($1::uuid, $2, $1::text, 'Other workspace')`, otherWorkspace, seedTenantID)
	insertNode := `INSERT INTO hierarchy_nodes (id, tenant_id, workspace_id, schema_id, node_type_key, parent_id, name, path, depth, created_by)
		SELECT $1, tenant_id, $2, schema_id, node_type_key, $3, $4, $5, $6, 'test' FROM hierarchy_nodes WHERE id=$7`
	mustExec(ctx, t, store, insertNode, foreignParent, otherWorkspace, nil, "Foreign parent", foreignParent+"/", 0, node)
	mustExec(ctx, t, store, insertNode, misplaced, workspace, foreignParent, "Misplaced", foreignParent+"/"+misplaced+"/", 1, node)
	t.Cleanup(func() {
		_, _ = store.Exec(ctx, `DELETE FROM identities WHERE id=$1`, person)
		_, _ = store.Exec(ctx, `DELETE FROM board_definitions WHERE id IN ($1, $2)`, board, decoy)
		_, _ = store.Exec(ctx, `DELETE FROM workspaces WHERE id=$1`, otherWorkspace)
	})
	scopes := []struct {
		kind     string
		resource any
	}{{"tenant", nil}, {"workspace", workspace}, {"hierarchy_node", node}, {"board", board}, {"hierarchy_node", id.NewID()}, {"hierarchy_node", misplaced}}
	for n, s := range scopes {
		mustExec(ctx, t, store, `INSERT INTO memberships (id, tenant_id, identity_id, resource_type, resource_id, role_keys, created_at)
			VALUES ($1, $2, $3, $4, $5, '["viewer"]', now() + ($6 * interval '1 second'))`, id.NewID(), seedTenantID, person, s.kind, s.resource, n)
	}

	var page struct{ Data []didentity.Membership }
	get("/memberships?identity_id="+person, &page)
	workspaceName := scalar[string](ctx, t, store, `SELECT name FROM workspaces WHERE id=$1`, workspace)
	nodeName := scalar[string](ctx, t, store, `SELECT name FROM hierarchy_nodes WHERE id=$1`, node)
	parentName := scalar[string](ctx, t, store, `SELECT p.name FROM hierarchy_nodes n JOIN hierarchy_nodes p ON p.id=n.parent_id WHERE n.id=$1`, node)
	if len(page.Data) != len(scopes) {
		t.Fatalf("got %d memberships, want %d", len(page.Data), len(scopes))
	}
	if page.Data[0].Resource != nil || page.Data[4].Resource != nil {
		t.Errorf("the tenant and a missing node must have no resource: %+v, %+v", page.Data[0].Resource, page.Data[4].Resource)
	}
	if got := page.Data[1].Resource; got == nil || got.Name != workspaceName || len(got.Path) != 0 || got.Archived {
		t.Errorf("workspace = %+v", got)
	}
	got := page.Data[2].Resource
	if got == nil || got.Name != nodeName || len(got.Path) < 2 || got.Path[0] != workspaceName || got.Path[len(got.Path)-1] != parentName {
		t.Errorf("node = %+v, want %s under %s ... %s", got, nodeName, workspaceName, parentName)
	}
	if want := (&didentity.MembershipResource{Name: "Misplaced", Path: []string{workspaceName}}); !reflect.DeepEqual(page.Data[5].Resource, want) {
		t.Errorf("misplaced node = %+v, want %+v without the other workspace's node", page.Data[5].Resource, want)
	}
	if want := (&didentity.MembershipResource{Name: "Old 100% board", Path: []string{workspaceName}, Archived: true}); !reflect.DeepEqual(page.Data[3].Resource, want) {
		t.Errorf("board = %+v, want %+v", page.Data[3].Resource, want)
	}

	mustExec(ctx, t, store, `UPDATE board_definitions SET archived_at=NULL WHERE id=$1`, board)
	var boards struct{ Data []struct{ ID string } }
	get("/boards?q="+url.QueryEscape("100% B"), &boards)
	if len(boards.Data) != 1 || boards.Data[0].ID != board {
		t.Errorf("boards by name = %+v, want only %s", boards.Data, board)
	}
}
