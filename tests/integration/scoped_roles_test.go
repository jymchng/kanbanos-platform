package integration

import (
	"context"
	"strings"
	"testing"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/id"
)

const (
	platformTeamNode = "d0000000-0000-4000-8000-000000000004" // parent of the project
	productTeamNode  = "d0000000-0000-4000-8000-000000000005" // a sibling branch
	projectNode      = "d0000000-0000-4000-8000-000000000006" // atlas coordinates here
	seededBoardID    = "e0000000-0000-4000-8000-000000000001" // owned by a node below the project
)

func seededCtx(ctx context.Context, identityID string, kind appctx.ActorType) context.Context {
	return appctx.WithIdentity(ctx, appctx.IdentityContext{ID: identityID, TenantID: seedTenantID, Type: kind})
}

func taskAt(nodeID, boardID string) dpolicy.Resource {
	res := dpolicy.Resource{Type: "task", TenantID: seedTenantID, AnyMembership: true,
		Attributes: map[string]any{"workspace_id": seedWorkspaceID}}
	if nodeID != "" {
		res.NodeID = &nodeID
	}
	if boardID != "" {
		res.BoardID = &boardID
	}
	return res
}

// docs/api/authorization.md: atlas holds agent_worker tenant-wide and
// agent_coordinator on one project node, "coordination rights only inside that
// project subtree".
func TestSeededCoordinatorStaysInItsProject(t *testing.T) {
	ctx, store := requireDatabase(t)
	policy := apppolicy.NewService(postgres.NewPolicyRepo(store))
	atlas := seededCtx(ctx, seedAgentID, appctx.ActorAgent)
	for _, tc := range []struct {
		name   string
		action string
		res    dpolicy.Resource
		want   bool
	}{
		{"assign in the project", "assign", taskAt(projectNode, ""), true},
		{"assign on the project's board", "assign", taskAt("", seededBoardID), true},
		{"assign above the project", "assign", taskAt(platformTeamNode, ""), false},
		{"assign in another branch", "assign", taskAt(productTeamNode, ""), false},
		{"tenant-wide claim in another branch", "claim", taskAt(productTeamNode, ""), true},
		{"tenant-wide claim in the project", "claim", taskAt(projectNode, ""), true},
	} {
		if d := policy.Authorize(atlas, tc.action, "task", tc.res); d.Allowed != tc.want {
			t.Errorf("%s: allowed = %v, want %v (%s)", tc.name, d.Allowed, tc.want, d.Reason)
		}
	}
}

// A check that names only the task or the board is decided on where it is.
func TestScopedRoleOnTaskNamedByID(t *testing.T) {
	ctx, store := requireDatabase(t)
	policy := apppolicy.NewService(postgres.NewPolicyRepo(store))
	atlas := seededCtx(ctx, seedAgentID, appctx.ActorAgent)
	_, ids := fixtureBoard(t, ctx, store, 2)
	mustExec(ctx, t, store, `UPDATE tasks SET node_id=$2 WHERE id=$1`, ids[0], projectNode)
	for i, want := range []bool{true, false} {
		res := dpolicy.Resource{Type: "task", ID: ids[i], TenantID: seedTenantID, AnyMembership: true}
		if d := policy.Authorize(atlas, dpolicy.ActionDelegate, "task", res); d.Allowed != want {
			t.Errorf("delegate task %d: allowed = %v, want %v (%s)", i, d.Allowed, want, d.Reason)
		}
	}
}

// TestAuthorizeQueryCount pins the statements one decision costs, and what
// ten decisions on the same place cost inside one request.
func TestAuthorizeQueryCount(t *testing.T) {
	counter := &statementCounter{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(counter))
	policy := apppolicy.NewService(postgres.NewPolicyRepo(store))

	member := func(scopes ...[2]string) context.Context {
		who := id.NewID()
		mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, display_name) VALUES ($1,$2,'human','Scoped')`, who, seedTenantID)
		t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM identities WHERE id=$1`, who) })
		for _, s := range scopes {
			mustExec(ctx, t, store, `INSERT INTO memberships (id, tenant_id, identity_id, resource_type, resource_id, role_keys)
				VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,'["member"]')`, id.NewID(), seedTenantID, who, s[0], s[1])
		}
		return seededCtx(ctx, who, appctx.ActorHuman)
	}
	tenant := [2]string{"tenant", ""}
	// How the board service asks: with the board's workspace, or by id only.
	board := dpolicy.Resource{Type: "board", ID: seededBoardID, TenantID: seedTenantID, AnyMembership: true,
		Attributes: map[string]any{"workspace_id": seedWorkspaceID}}
	bareBoard := board
	bareBoard.Attributes = nil
	for _, tc := range []struct {
		name     string
		who      context.Context
		res      dpolicy.Resource
		one, ten int
	}{
		{"tenant", member(tenant), taskAt(projectNode, seededBoardID), 3, 3},
		{"tenant+workspace", member(tenant, [2]string{"workspace", seedWorkspaceID}), taskAt(projectNode, seededBoardID), 3, 3},
		{"tenant+board", member(tenant, [2]string{"board", seededBoardID}), taskAt(projectNode, seededBoardID), 3, 3},
		{"tenant+node", member(tenant, [2]string{"hierarchy_node", projectNode}), taskAt(projectNode, seededBoardID), 4, 4},
		{"tenant+two nodes", member(tenant, [2]string{"hierarchy_node", projectNode}, [2]string{"hierarchy_node", productTeamNode}), taskAt(projectNode, seededBoardID), 4, 4},
		{"node", member([2]string{"hierarchy_node", projectNode}), taskAt(projectNode, seededBoardID), 4, 4},
		{"tenant, board by id", member(tenant), bareBoard, 3, 3},
		{"tenant+board, stored board", member(tenant, [2]string{"board", seededBoardID}), board, 3, 3},
		{"tenant+workspace, stored board", member(tenant, [2]string{"workspace", seedWorkspaceID}), board, 3, 3},
		{"tenant+node, stored board", member(tenant, [2]string{"hierarchy_node", projectNode}), board, 4, 4},
		{"tenant+board, board by id", member(tenant, [2]string{"board", seededBoardID}), bareBoard, 4, 4},
	} {
		counter.reset()
		policy.Authorize(tc.who, "edit", tc.res.Type, tc.res)
		one := len(counter.snapshot())
		counter.reset()
		request := apppolicy.WithRequestMemo(tc.who)
		for range 10 {
			policy.Authorize(request, "edit", tc.res.Type, tc.res)
		}
		statements := counter.snapshot()
		t.Logf("%-30s one check: %d statements, ten in a request: %d", tc.name, one, len(statements))
		if one != tc.one || len(statements) != tc.ten {
			t.Errorf("%s: statements = %d and %d, want %d and %d:\n%s", tc.name, one, len(statements), tc.one, tc.ten, strings.Join(statements, "\n"))
		}
	}
}

// The access report must agree with the engine: what it lists is refused now,
// and what the caller's scope covers is not listed.
func TestAccessReport(t *testing.T) {
	ctx, store := requireDatabase(t, postgres.ReadOnly())
	if _, err := store.Exec(ctx, `UPDATE roles SET name=name`); err == nil {
		t.Fatal("the report's connection must refuse writes")
	}
	ctx, store = requireDatabase(t)
	boardID, ids := fixtureBoard(t, ctx, store, 2)
	mustExec(ctx, t, store, `UPDATE tasks SET node_id=$2 WHERE id=$1`, ids[0], projectNode)
	repo := postgres.NewPolicyRepo(store)
	policy := apppolicy.NewService(repo)
	changes, err := policy.AccessReport(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, l := range changes.Lost {
		if l.Identity.ID == seedAgentID {
			got[l.Resource.Res.ID] = strings.Join(l.Actions, ",")
		} else if l.Identity.Name == "scout" {
			t.Errorf("tenant-wide member listed: %+v", l)
		}
	}
	for resource, want := range map[string]string{
		productTeamNode: "assign,delegate", platformTeamNode: "assign,delegate", boardID: "assign,delegate", ids[1]: "assign,delegate",
		projectNode: "", seededBoardID: "", ids[0]: "",
	} {
		if got[resource] != want {
			t.Errorf("atlas on %s loses %q, want %q", resource, got[resource], want)
		}
	}
	atlas := seededCtx(ctx, seedAgentID, appctx.ActorAgent)
	for _, l := range changes.Lost {
		if l.Identity.ID == seedAgentID && l.Resource.Kind == "node" {
			if d := policy.Authorize(atlas, "assign", l.Resource.Res.Type, l.Resource.Res); d.Allowed {
				t.Errorf("listed as lost but allowed: %s", l.Resource.Label)
			}
		}
	}
}
