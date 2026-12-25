package policy_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
)

// scopedRepo is workspace w1 with the tree n1 > n2 and the unrelated node n9.
// Board b2 belongs to n2, b9 to n9 and b0 to no node. Every identity is a
// tenant-wide viewer; the ones with a scope also edit there, and "only-..."
// identities hold nothing but that scope.
func scopedRepo() *fakePolicyRepo {
	row := func(kind, id, workspace string) apppolicy.MembershipRow {
		return apppolicy.MembershipRow{ResourceType: kind, ResourceID: id, WorkspaceID: workspace, RoleKeys: []string{"editor"}}
	}
	repo := &fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{"viewer": {tenantMembership("viewer")}, "tenant": {tenantMembership("editor")}},
		roles: map[string]dpolicy.Role{
			"viewer": {Key: "viewer", Permissions: []string{"view"}},
			"editor": {Key: "editor", Permissions: []string{"view", "edit", "create"}},
		},
		ancestors: map[string][]string{"n2": {"n1"}},
		places: map[string]apppolicy.Placement{
			"b2":       {BoardID: "b2", BoardNodePath: []string{"n1", "n2"}, WorkspaceID: "w1"},
			"b9":       {BoardID: "b9", BoardNodePath: []string{"n9"}, WorkspaceID: "w1"},
			"b0":       {BoardID: "b0", WorkspaceID: "w1"},
			"on-n2":    {NodePath: []string{"n1", "n2"}, WorkspaceID: "w1"},
			"on-b9":    {BoardID: "b9", BoardNodePath: []string{"n9"}, WorkspaceID: "w1"},
			"unplaced": {WorkspaceID: "w1"},
		},
	}
	for name, m := range map[string]apppolicy.MembershipRow{
		"workspace": row("workspace", "w1", ""), "other-workspace": row("workspace", "w2", ""),
		"node": row("hierarchy_node", "n1", "w1"), "board": row("board", "b9", "w1"),
	} {
		repo.memberships[name] = []apppolicy.MembershipRow{tenantMembership("viewer"), m}
		repo.memberships["only-"+name] = []apppolicy.MembershipRow{m}
	}
	repo.memberships["node+board"] = []apppolicy.MembershipRow{row("hierarchy_node", "n1", "w1"), row("board", "b9", "w1")}
	return repo
}

func TestRolesCountOnlyWhereTheirMembershipCovers(t *testing.T) {
	const everyone = "tenant workspace other-workspace node board only-workspace only-other-workspace only-node only-board node+board"
	at := func(node, board string) dpolicy.Resource {
		res := dpolicy.Resource{Type: "task", TenantID: "t1", AnyMembership: true, Attributes: map[string]any{"workspace_id": "w1"}}
		if node != "" {
			res.NodeID = &node
		}
		if board != "" {
			res.BoardID = &board
		}
		return res
	}
	byID := func(kind, id string) dpolicy.Resource {
		return dpolicy.Resource{Type: kind, ID: id, TenantID: "t1", AnyMembership: true}
	}
	foreign := at("n9", "")
	foreign.Attributes = map[string]any{"workspace_id": "w3"}
	for _, tc := range []struct {
		name string
		res  dpolicy.Resource
		want string // who may edit
	}{
		{"node in the subtree", at("n2", ""), "tenant workspace node only-node node+board"},
		{"the membership's node", at("n1", ""), "tenant workspace node only-node node+board"},
		{"unrelated node", at("n9", ""), "tenant workspace"},
		{"node of another workspace", foreign, "tenant"},
		{"board in the subtree", at("", "b2"), "tenant workspace node"},
		{"unrelated board", at("", "b9"), "tenant workspace board only-board node+board"},
		{"board on no node", at("", "b0"), "tenant workspace"},
		{"own node on an unrelated board", at("n2", "b9"), "tenant workspace node board only-node only-board node+board"},
		{"on no node or board", at("", ""), "tenant workspace node board only-workspace only-node only-board node+board"},
		{"task by id in the subtree", byID("task", "on-n2"), "tenant workspace node only-workspace only-node node+board"},
		{"task by id on a board", byID("task", "on-b9"), "tenant workspace board only-workspace only-board node+board"},
		{"task by id on neither", byID("task", "unplaced"), "tenant workspace node board only-workspace only-node only-board node+board"},
		{"board definition in the subtree", byID("board", "b2"), "tenant workspace node only-workspace only-node node+board"},
		{"other board definition", byID("board", "b9"), "tenant workspace board only-workspace only-board node+board"},
		{"unknown board", byID("board", "gone"), "tenant"},
		{"tenant administration", dpolicy.Resource{Type: "tenant", TenantID: "t1"}, "tenant"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := apppolicy.NewService(scopedRepo())
			allowed := map[string]bool{}
			for _, who := range strings.Fields(tc.want) {
				allowed[who] = true
			}
			for _, who := range strings.Fields(everyone + " viewer stranger") {
				if d := svc.Authorize(humanCtx(who), "edit", tc.res.Type, tc.res); d.Allowed != allowed[who] {
					t.Errorf("%s: allowed = %v, want %v (%s)", who, d.Allowed, allowed[who], d.Reason)
				}
			}
		})
	}
}

// A board definition is readable in its whole workspace, what is on it is not.
func TestBoardDefinitionsStayReadableInTheirWorkspace(t *testing.T) {
	svc := apppolicy.NewService(scopedRepo())
	board := "b9"
	definition := dpolicy.Resource{Type: "board", ID: board, TenantID: "t1", AnyMembership: true}
	content := definition
	content.BoardID = &board
	for who, want := range map[string][2]bool{
		"only-node": {true, false}, "only-board": {true, true}, "only-workspace": {true, false},
		"only-other-workspace": {false, false}, "viewer": {true, true},
	} {
		if d := svc.Authorize(humanCtx(who), "view", "board", definition); d.Allowed != want[0] {
			t.Errorf("%s reads the definition: %v, want %v (%s)", who, d.Allowed, want[0], d.Reason)
		}
		if d := svc.Authorize(humanCtx(who), "view", "board", content); d.Allowed != want[1] {
			t.Errorf("%s reads the content: %v, want %v (%s)", who, d.Allowed, want[1], d.Reason)
		}
	}
}

// On create the workspace is what the caller typed. When the node is in another
// one, a role in neither workspace counts.
func TestCreateNeedsTheNodeInTheNamedWorkspace(t *testing.T) {
	repo := scopedRepo()
	node := "n9"
	res := dpolicy.Resource{Type: "task", TenantID: "t1", NodeID: &node, AnyMembership: true, Attributes: map[string]any{"workspace_id": "w1"}}
	repo.places[""] = apppolicy.Placement{WorkspaceID: "w2"} // the node is in w2
	svc := apppolicy.NewService(repo)
	for _, who := range []string{"workspace", "other-workspace"} {
		if d := svc.Authorize(humanCtx(who), "create", "task", res); d.Allowed {
			t.Errorf("%s creates on a node outside the named workspace: %+v", who, d)
		}
	}
	res.Attributes["workspace_id"] = "w2"
	if d := svc.Authorize(humanCtx("other-workspace"), "create", "task", res); !d.Allowed {
		t.Errorf("create on a node of the caller's workspace: %+v", d)
	}
}

type brokenLookups struct {
	*fakePolicyRepo
	places, caps error
}

func (b brokenLookups) Placement(ctx context.Context, tenantID string, ref apppolicy.PlaceRef) (apppolicy.Placement, error) {
	if b.places != nil {
		return apppolicy.Placement{}, b.places
	}
	return b.fakePolicyRepo.Placement(ctx, tenantID, ref)
}

func (b brokenLookups) ProfileCapabilities(ctx context.Context, tenantID, identityID string) ([]string, error) {
	return nil, b.caps
}

func TestScopeLookupErrorsDeny(t *testing.T) {
	down := errors.New("db down")
	node := "n2"
	res := dpolicy.Resource{Type: "task", TenantID: "t1", NodeID: &node}
	d := apppolicy.NewService(brokenLookups{fakePolicyRepo: scopedRepo(), places: down}).Authorize(humanCtx("node"), "edit", "task", res)
	if d.Allowed || !errors.Is(d.Err, down) {
		t.Errorf("placement error: %+v, want a denial carrying the error", d)
	}
	for _, effect := range []string{"deny", "allow"} {
		repo := scopedRepo()
		repo.rules = []dpolicy.Rule{{Key: "r", Effect: effect, Condition: dpolicy.CondHasCapability, ConditionValue: json.RawMessage(`"x"`)}}
		who := map[string]string{"deny": "tenant", "allow": "viewer"}[effect]
		d := apppolicy.NewService(brokenLookups{fakePolicyRepo: repo, caps: down}).Authorize(humanCtx(who), "edit", "task", res)
		if d.Allowed || !errors.Is(d.Err, down) {
			t.Errorf("capability error in a %s rule: %+v, want a denial carrying the error", effect, d)
		}
	}
}

// Node conditions depend on where memberships are held, not on roles.
func TestNodeConditionsFollowNodeMemberships(t *testing.T) {
	for condition, want := range map[dpolicy.ConditionType]map[string]bool{
		dpolicy.CondSameNode:      {"node": true, "viewer": false, "board": false},
		dpolicy.CondInNodeSubtree: {"node": true, "viewer": true, "only-node": true},
	} {
		repo := scopedRepo()
		repo.rules = []dpolicy.Rule{{Key: "r", Effect: "allow", Actions: []string{"approve"}, Condition: condition}}
		svc := apppolicy.NewService(repo)
		node := "n2"
		for who, allowed := range want {
			if d := svc.Authorize(humanCtx(who), "approve", "task", dpolicy.Resource{Type: "task", TenantID: "t1", NodeID: &node}); d.Allowed != allowed {
				t.Errorf("%s for %s: allowed = %v, want %v (%s)", condition, who, d.Allowed, allowed, d.Reason)
			}
		}
	}
}
