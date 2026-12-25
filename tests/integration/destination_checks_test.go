package integration

import (
	"context"
	"strings"
	"testing"

	appboard "github.com/kanbanos/platform/internal/application/board"
	apphierarchy "github.com/kanbanos/platform/internal/application/hierarchy"
	appidentity "github.com/kanbanos/platform/internal/application/identity"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

const (
	websiteNode  = "d0000000-0000-4000-8000-000000000007" // project in the other branch
	boardNode    = "d0000000-0000-4000-8000-000000000008" // owns seededBoardID, below projectNode
	seedSchemaID = "c0000000-0000-4000-8000-000000000001"
)

// destinations is two workspaces and, in the seeded one, two projects with
// boards: the seeded board and second belong to projectNode, website to
// websiteNode.
type destinations struct {
	ctx                                  context.Context
	store                                *postgres.Store
	tasks                                *apptask.Service
	boards                               *appboard.Service
	nodes                                *apphierarchy.Service
	otherWorkspace, otherNode            string
	second, website, otherWorkspaceBoard string
}

func newDestinations(t *testing.T) *destinations {
	ctx, store := requireDatabase(t)
	policy := apppolicy.NewService(postgres.NewPolicyRepo(store))
	workflows := appworkflow.NewService(postgres.NewWorkflowRepo(store))
	d := &destinations{ctx: ctx, store: store, otherWorkspace: id.NewID(), otherNode: id.NewID(),
		nodes: apphierarchy.NewService(postgres.NewHierarchyRepo(store), policy, postgres.NewOutboxPublisher(store))}
	d.tasks = apptask.NewService(postgres.NewTaskRepo(store), workflows,
		apptask.NewTaskTypeService(postgres.NewTaskTypeRepo(store), policy), policy, postgres.NewOutboxPublisher(store), store,
		appidentity.NewService(postgres.NewIdentityRepo(store), policy))
	d.boards = appboard.NewService(postgres.NewBoardRepo(store), d.tasks, workflows, policy)

	mustExec(ctx, t, store, `INSERT INTO workspaces (id, tenant_id, slug, name) VALUES ($1::uuid,$2,$1::text,'Other workspace')`, d.otherWorkspace, seedTenantID)
	t.Cleanup(func() {
		clean := context.Background()
		_, _ = store.Exec(clean, `DELETE FROM tasks WHERE title LIKE 'destination check%'`)
		_, _ = store.Exec(clean, `DELETE FROM card_templates WHERE name LIKE 'destination check%'`)
		_, _ = store.Exec(clean, `DELETE FROM board_definitions WHERE name LIKE 'destination check%'`)
		_, _ = store.Exec(clean, `DELETE FROM hierarchy_nodes WHERE workspace_id=$1`, d.otherWorkspace)
		_, _ = store.Exec(clean, `DELETE FROM workspaces WHERE id=$1`, d.otherWorkspace)
	})
	mustExec(ctx, t, store, `INSERT INTO hierarchy_nodes (id, tenant_id, workspace_id, schema_id, node_type_key, name, path, created_by)
		VALUES ($1::uuid,$2,$3,$4,'project','Other project','/'||$1::text||'/','test')`, d.otherNode, seedTenantID, d.otherWorkspace, seedSchemaID)
	d.second = d.board(t, seedWorkspaceID, projectNode)
	d.website = d.board(t, seedWorkspaceID, websiteNode)
	d.otherWorkspaceBoard = d.board(t, d.otherWorkspace, d.otherNode)
	return d
}

func (d *destinations) board(t *testing.T, workspace, owner string) string {
	boardID := id.NewID()
	mustExec(d.ctx, t, d.store, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, owner_node_id, created_by)
		VALUES ($1::uuid,$2,$3,'d_'||replace($1::text,'-',''),'destination check','software_dev',$4,'test')`, boardID, seedTenantID, workspace, owner)
	return boardID
}

// as returns the context of a new identity with {scope, resource id, role} memberships.
func (d *destinations) as(t *testing.T, memberships ...[3]string) context.Context {
	who := id.NewID()
	mustExec(d.ctx, t, d.store, `INSERT INTO identities (id, tenant_id, type, display_name) VALUES ($1,$2,'human','Destination')`, who, seedTenantID)
	t.Cleanup(func() { _, _ = d.store.Exec(context.Background(), `DELETE FROM identities WHERE id=$1`, who) })
	for _, m := range memberships {
		mustExec(d.ctx, t, d.store, `INSERT INTO memberships (id, tenant_id, identity_id, resource_type, resource_id, role_keys)
			VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,jsonb_build_array($6::text))`, id.NewID(), seedTenantID, who, m[0], m[1], m[2])
	}
	return seededCtx(d.ctx, who, appctx.ActorHuman)
}

func (d *destinations) create(as context.Context, workspace, node, board, parent string) (*dtask.Task, error) {
	return d.tasks.Create(as, apptask.CreateInput{WorkspaceID: workspace, TypeKey: "task", Title: "destination check",
		Priority: "medium", NodeID: optional(node), BoardID: optional(board), ParentID: optional(parent)})
}

// card stores a card as the platform, which every place accepts.
func (d *destinations) card(t *testing.T, node, board string) *dtask.Task {
	t.Helper()
	c, err := d.create(seededCtx(d.ctx, id.NewID(), appctx.ActorSystem), seedWorkspaceID, node, board, "")
	if err != nil {
		t.Fatalf("store card: %v", err)
	}
	return c
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

const (
	accepted  apperrors.Code = ""
	forbidden                = apperrors.CodeForbidden
	invalid                  = apperrors.CodeValidation
)

func wantCode(t *testing.T, err error, want apperrors.Code) {
	t.Helper()
	got := accepted
	if err != nil {
		got = apperrors.CodeOf(err)
	}
	if got != want {
		t.Errorf("result = %q (%v), want %q", got, err, want)
	}
}

func TestCardMoveChecksTheDestination(t *testing.T) {
	d := newDestinations(t)
	viewer := [3]string{"tenant", "", "viewer"}
	projectMember := d.as(t, viewer, [3]string{"hierarchy_node", projectNode, "member"})
	projectOnly := d.as(t, [3]string{"hierarchy_node", projectNode, "member"})
	workspaceMember := d.as(t, viewer, [3]string{"workspace", seedWorkspaceID, "member"})
	boardMember := d.as(t, viewer, [3]string{"board", seededBoardID, "member"})
	bothBoards := d.as(t, viewer, [3]string{"board", seededBoardID, "member"}, [3]string{"board", d.website, "member"})
	tenantMember := d.as(t, [3]string{"tenant", "", "member"})
	platform := seededCtx(d.ctx, id.NewID(), appctx.ActorSystem)

	for _, tc := range []struct {
		name            string
		who             context.Context
		node, board, to string
		want            apperrors.Code
	}{
		{"project member, board of the project", projectMember, "", seededBoardID, d.second, accepted},
		{"project member, board of another project", projectMember, "", seededBoardID, d.website, forbidden},
		{"project member, the card's node is no permission there", projectMember, projectNode, seededBoardID, d.website, forbidden},
		{"project member, the board it is on already", projectMember, projectNode, seededBoardID, seededBoardID, accepted},
		{"node membership alone, board of the project", projectOnly, projectNode, seededBoardID, d.second, accepted},
		{"node membership alone, board of another project", projectOnly, projectNode, seededBoardID, d.website, forbidden},
		{"workspace member, inside the workspace", workspaceMember, "", seededBoardID, d.website, accepted},
		{"workspace member, another workspace", workspaceMember, "", seededBoardID, d.otherWorkspaceBoard, invalid},
		{"board member, another board", boardMember, "", seededBoardID, d.second, forbidden},
		{"member of both boards", bothBoards, "", seededBoardID, d.website, accepted},
		{"no edit where the card is", projectMember, "", d.website, seededBoardID, forbidden},
		{"tenant member", tenantMember, "", seededBoardID, d.website, accepted},
		{"tenant member, another workspace", tenantMember, "", seededBoardID, d.otherWorkspaceBoard, invalid},
		{"seeded alice", seededCtx(d.ctx, seedHumanID, appctx.ActorHuman), "", seededBoardID, d.website, accepted},
		{"platform", platform, "", seededBoardID, d.website, accepted},
		{"platform, another workspace", platform, "", seededBoardID, d.otherWorkspaceBoard, invalid},
	} {
		t.Run("board/"+tc.name, func(t *testing.T) {
			c := d.card(t, tc.node, tc.board)
			_, err := d.tasks.Update(tc.who, seedTenantID, c.ID, dtask.UpdateInput{ExpectedVersion: c.Version, BoardID: &tc.to})
			wantCode(t, err, tc.want)
			after, err := d.tasks.Get(platform, seedTenantID, c.ID)
			if err != nil {
				t.Fatal(err)
			}
			if moved := after.BoardID != nil && *after.BoardID == tc.to; moved != (tc.want == accepted) {
				t.Errorf("stored board = %v, want moved = %v", after.BoardID, tc.want == accepted)
			}
		})
	}

	here, there := d.card(t, "", seededBoardID), d.card(t, "", d.website)
	for _, tc := range []struct {
		name   string
		who    context.Context
		parent string
		want   apperrors.Code
	}{
		{"parent in the project", projectMember, here.ID, accepted},
		{"parent in another project", projectMember, there.ID, forbidden},
		{"tenant member", tenantMember, there.ID, accepted},
	} {
		t.Run("parent/"+tc.name, func(t *testing.T) {
			c := d.card(t, "", seededBoardID)
			_, err := d.tasks.Update(tc.who, seedTenantID, c.ID, dtask.UpdateInput{ExpectedVersion: c.Version, ParentID: &tc.parent})
			wantCode(t, err, tc.want)
			_, err = d.create(tc.who, seedWorkspaceID, "", seededBoardID, tc.parent)
			wantCode(t, err, tc.want)
		})
	}
}

// A card that names a node and a board is on both, so both must accept it.
func TestCardCreateChecksEveryPlace(t *testing.T) {
	d := newDestinations(t)
	viewer := [3]string{"tenant", "", "viewer"}
	projectMember := d.as(t, viewer, [3]string{"hierarchy_node", projectNode, "member"})
	projectOnly := d.as(t, [3]string{"hierarchy_node", projectNode, "member"})
	boardMember := d.as(t, viewer, [3]string{"board", seededBoardID, "member"})
	tenantMember := d.as(t, [3]string{"tenant", "", "member"})
	for _, tc := range []struct {
		name        string
		who         context.Context
		node, board string
		want        apperrors.Code
	}{
		{"node and board of the project", projectMember, projectNode, seededBoardID, accepted},
		{"node and board of the project, node membership alone", projectOnly, projectNode, seededBoardID, accepted},
		{"board of another project", projectMember, projectNode, d.website, forbidden},
		{"node of another project", projectMember, websiteNode, seededBoardID, forbidden},
		{"board member, the board alone", boardMember, "", seededBoardID, accepted},
		{"board member, the board's own node", boardMember, boardNode, seededBoardID, accepted},
		{"board member, another node", boardMember, websiteNode, seededBoardID, forbidden},
		{"tenant member", tenantMember, projectNode, d.website, accepted},
		{"tenant member, node of another workspace", tenantMember, d.otherNode, seededBoardID, invalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := d.create(tc.who, seedWorkspaceID, tc.node, tc.board, "")
			wantCode(t, err, tc.want)
		})
	}

	template, err := d.tasks.CreateCardTemplate(seededCtx(d.ctx, seedHumanID, appctx.ActorHuman), seedTenantID, dtask.CardTemplateInput{
		WorkspaceID: seedWorkspaceID, BoardID: &d.website, Name: "destination check", TypeKey: "task", Priority: "medium"})
	if err != nil {
		t.Fatal(err)
	}
	for who, want := range map[context.Context]apperrors.Code{projectMember: forbidden, tenantMember: accepted} {
		_, err := d.tasks.Create(who, apptask.CreateInput{TemplateID: template.ID, Title: "destination check", NodeID: optional(projectNode)})
		wantCode(t, err, want)
	}
}

func TestBoardOwnerNodeNeedsConfigure(t *testing.T) {
	d := newDestinations(t)
	projectAdmin := d.as(t, [3]string{"tenant", "", "viewer"}, [3]string{"hierarchy_node", projectNode, "workspace_admin"})
	workspaceAdmin := d.as(t, [3]string{"tenant", "", "viewer"}, [3]string{"workspace", seedWorkspaceID, "workspace_admin"})
	alice := seededCtx(d.ctx, seedHumanID, appctx.ActorHuman)
	columns := []dboard.Column{{Key: "backlog", Label: "Backlog", StateKeys: []string{"backlog"}}}

	for _, tc := range []struct {
		name, owner string
		who         context.Context
		want        apperrors.Code
	}{
		{"project admin, no owner", "", projectAdmin, accepted},
		{"project admin, own project", projectNode, projectAdmin, accepted},
		{"project admin, another project", websiteNode, projectAdmin, forbidden},
		{"workspace admin", websiteNode, workspaceAdmin, accepted},
		{"alice", websiteNode, alice, accepted},
		{"alice, node of another workspace", d.otherNode, alice, invalid},
	} {
		key := "d_" + strings.ReplaceAll(id.NewID(), "-", "")
		t.Run("create/"+tc.name, func(t *testing.T) {
			_, err := d.boards.Create(tc.who, appboard.CreateInput{WorkspaceID: seedWorkspaceID, Key: key,
				Name: "destination check", WorkflowKey: "software_dev", OwnerNodeID: optional(tc.owner), Columns: columns})
			wantCode(t, err, tc.want)
		})
	}

	importAs := func(who context.Context, workspace, key, owner string, dry bool) (*dboard.TransferResult, error) {
		return d.boards.Import(who, seedTenantID, seedHumanID, appboard.ImportInput{WorkspaceID: workspace, Conflict: dboard.ConflictReplace, DryRun: dry,
			Document: dboard.TransferDocument{Format: dboard.TransferFormat, FormatVersion: dboard.CurrentTransferVersion, Board: dboard.BoardExport{
				Key: key, Name: "destination check", WorkflowKey: "software_dev", OwnerNodeID: optional(owner), Columns: columns}}})
	}
	ownerOf := func(t *testing.T, boardID string) string {
		b, err := d.boards.Get(alice, seedTenantID, boardID)
		if err != nil {
			t.Fatal(err)
		}
		if b.OwnerNodeID == nil {
			return ""
		}
		return *b.OwnerNodeID
	}
	keyOf := func(boardID string) string { return "d_" + strings.ReplaceAll(boardID, "-", "") }
	newKey := func() string { return keyOf(id.NewID()) }

	t.Run("import/another project", func(t *testing.T) {
		for _, dry := range []bool{true, false} {
			_, err := importAs(projectAdmin, seedWorkspaceID, newKey(), websiteNode, dry)
			wantCode(t, err, forbidden)
		}
	})
	t.Run("import/own project", func(t *testing.T) {
		_, err := importAs(projectAdmin, seedWorkspaceID, newKey(), projectNode, false)
		wantCode(t, err, accepted)
	})
	t.Run("import/replace gives the board to another project", func(t *testing.T) {
		_, err := importAs(projectAdmin, seedWorkspaceID, keyOf(d.second), websiteNode, false)
		wantCode(t, err, forbidden)
		if got := ownerOf(t, d.second); got != projectNode {
			t.Errorf("owner = %s, want it unchanged", got)
		}
	})
	t.Run("import/replace keeps the owner", func(t *testing.T) {
		boardMember := d.as(t, [3]string{"tenant", "", "viewer"}, [3]string{"board", d.website, "workspace_admin"})
		_, err := importAs(boardMember, seedWorkspaceID, keyOf(d.website), websiteNode, false)
		wantCode(t, err, accepted)
	})
	// A document exported elsewhere names a node this workspace does not have.
	t.Run("import/into another workspace leaves the owner out", func(t *testing.T) {
		for _, owner := range []string{projectNode, id.NewID()} {
			result, err := importAs(alice, d.otherWorkspace, newKey(), owner, false)
			if err != nil {
				t.Fatal(err)
			}
			if got := ownerOf(t, result.BoardID); got != "" || result.Actions[0].Reason == "" {
				t.Errorf("owner = %q, reason = %q; want no owner and a reason", got, result.Actions[0].Reason)
			}
		}
		if _, err := importAs(alice, d.otherWorkspace, keyOf(d.otherWorkspaceBoard), projectNode, false); err != nil {
			t.Fatal(err)
		}
		if got := ownerOf(t, d.otherWorkspaceBoard); got != d.otherNode {
			t.Errorf("replace with a foreign owner: owner = %q, want it unchanged", got)
		}
	})
}

// Cards follow their node, so a node stays in its workspace.
func TestNodeStaysInItsWorkspace(t *testing.T) {
	d := newDestinations(t)
	alice := seededCtx(d.ctx, seedHumanID, appctx.ActorHuman)
	_, err := d.nodes.MoveNode(alice, seedTenantID, d.otherNode, apphierarchy.MoveInput{NewParentID: optional(productTeamNode)})
	wantCode(t, err, invalid)
	_, err = d.nodes.CreateNode(alice, seedTenantID, seedHumanID, apphierarchy.CreateNodeInput{WorkspaceID: d.otherWorkspace, SchemaID: seedSchemaID,
		NodeTypeKey: "project", Name: "Misplaced", ParentID: optional(productTeamNode)})
	wantCode(t, err, invalid)
}
