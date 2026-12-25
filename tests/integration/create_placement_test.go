package integration

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	appentity "github.com/kanbanos/platform/internal/application/entity"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

// secondWorkspace adds a workspace with one node to the seeded tenant.
func secondWorkspace(ctx context.Context, t *testing.T, store *postgres.Store) (workspaceID, nodeID string) {
	t.Helper()
	workspaceID, nodeID = id.NewID(), id.NewID()
	mustExec(ctx, t, store, `INSERT INTO workspaces (id, tenant_id, name, slug) VALUES ($1::uuid,$2,'Second',$1::text)`, workspaceID, seedTenantID)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM workspaces WHERE id=$1`, workspaceID) })
	mustExec(ctx, t, store, `INSERT INTO hierarchy_nodes (id, tenant_id, workspace_id, schema_id, node_type_key, name, path, created_by)
		SELECT $1::uuid, tenant_id, $2, schema_id, node_type_key, 'Second', '/' || $1::text || '/', 'test' FROM hierarchy_nodes WHERE id=$3`,
		nodeID, workspaceID, projectNode)
	return workspaceID, nodeID
}

// viewerWith is a tenant-wide viewer who is also a member on one scope.
func viewerWith(ctx context.Context, t *testing.T, store *postgres.Store, kind, resourceID string) (context.Context, string) {
	t.Helper()
	who := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, display_name) VALUES ($1,$2,'human','Scoped member')`, who, seedTenantID)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM identities WHERE id=$1`, who) })
	mustExec(ctx, t, store, `INSERT INTO memberships (id, tenant_id, identity_id, resource_type, resource_id, role_keys) VALUES
		($1,$3,$4,'tenant',NULL,'["viewer"]'), ($2,$3,$4,$5,$6,'["member"]')`, id.NewID(), id.NewID(), seedTenantID, who, kind, resourceID)
	return seededCtx(ctx, who, appctx.ActorHuman), who
}

// A card or entity and the node it is placed on are in one workspace, so a role
// in one workspace cannot be used to create in another.
func TestCreateRejectsANodeOfAnotherWorkspace(t *testing.T) {
	ctx, store := requireDatabase(t)
	second, secondNode := secondWorkspace(ctx, t, store)
	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	tasks := apptask.NewService(postgres.NewTaskRepo(store), appworkflow.NewService(postgres.NewWorkflowRepo(store)),
		apptask.NewTaskTypeService(postgres.NewTaskTypeRepo(store), policies), policies, postgres.NewOutboxPublisher(store), store, nil)
	entities := appentity.NewService(postgres.NewEntityRepo(store), policies)
	admin := seededCtx(ctx, seedHumanID, appctx.ActorHuman)
	entityType := "placement_" + id.NewID()[:8]
	if _, err := entities.UpsertType(admin, appentity.EntityTypeInput{Key: entityType, Name: "Placement"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM entities WHERE type_key=$1`, entityType)
		_, _ = store.Exec(context.Background(), `DELETE FROM entity_type_definitions WHERE key=$1`, entityType)
	})
	inWorkspace, _ := viewerWith(ctx, t, store, "workspace", second)
	onNode, _ := viewerWith(ctx, t, store, "hierarchy_node", secondNode)

	seededBoard, ownNode, unknown := seededBoardID, projectNode, id.NewID()
	for _, tc := range []struct {
		name string
		who  context.Context
		in   apptask.CreateInput
		ok   bool
	}{
		{"workspace member, foreign board, own node", inWorkspace, apptask.CreateInput{WorkspaceID: seedWorkspaceID, BoardID: &seededBoard, NodeID: &secondNode}, false},
		{"node member, foreign board, own node", onNode, apptask.CreateInput{WorkspaceID: seedWorkspaceID, BoardID: &seededBoard, NodeID: &secondNode}, false},
		{"admin, node of another workspace", admin, apptask.CreateInput{WorkspaceID: seedWorkspaceID, NodeID: &secondNode}, false},
		{"admin, unknown node", admin, apptask.CreateInput{WorkspaceID: seedWorkspaceID, NodeID: &unknown}, false},
		{"admin, board and node of the workspace", admin, apptask.CreateInput{WorkspaceID: seedWorkspaceID, BoardID: &seededBoard, NodeID: &ownNode}, true},
		{"workspace member, own node", inWorkspace, apptask.CreateInput{WorkspaceID: second, NodeID: &secondNode}, true},
	} {
		tc.in.TypeKey, tc.in.Title = "task", "Placement"
		created, err := tasks.Create(tc.who, tc.in)
		if created != nil {
			cleanupTask(t, ctx, store, created.ID)
		}
		if tc.ok && err != nil || !tc.ok && !apperrors.Is(err, apperrors.CodeValidation) {
			t.Errorf("card: %s: err = %v, want accepted = %v (else a validation error)", tc.name, err, tc.ok)
		}
	}
	for _, tc := range []struct {
		name, workspace string
		who             context.Context
		ok              bool
	}{
		{"workspace member, foreign workspace, own node", seedWorkspaceID, inWorkspace, false},
		{"node member, foreign workspace, own node", seedWorkspaceID, onNode, false},
		{"admin, node of another workspace", seedWorkspaceID, admin, false},
		{"workspace member, own node", second, inWorkspace, true},
	} {
		_, err := entities.CreateEntity(tc.who, appentity.EntityInput{WorkspaceID: tc.workspace, TypeKey: entityType, Title: "Placement",
			HierarchyNodeID: &secondNode, Attributes: json.RawMessage(`{}`)})
		if tc.ok != (err == nil) {
			t.Errorf("entity: %s: err = %v, want accepted = %v", tc.name, err, tc.ok)
		}
	}
}

// Memberships on deleted nodes grant nothing now, but their roles used to count
// elsewhere: the report an operator reads must name them.
func TestAccessReportNamesMembershipsOnDeletedNodes(t *testing.T) {
	ctx, store := requireDatabase(t)
	gone := id.NewID()
	_, who := viewerWith(ctx, t, store, "hierarchy_node", gone)

	bin := filepath.Join(t.TempDir(), "access-report")
	build := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/access-report")
	build.Dir = filepath.Join("..", "..")
	build.Env = withGoPath(os.Environ())
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/access-report: %v\n%s", err, out)
	}
	report := exec.CommandContext(ctx, bin)
	report.Env = append(os.Environ(), "DATABASE_URL="+databaseURL(t))
	out, err := report.CombinedOutput()
	if err != nil {
		t.Fatalf("report: %v\n%s", err, out)
	}
	for _, want := range []string{gone, who, "member"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the report does not mention %q:\n%s", want, out)
		}
	}
}
