package policy_test

import (
	"slices"
	"strings"
	"testing"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
)

// Authorization and transition rules must see the same roles on a card. One
// caller holds a role of its own through every kind of membership, and every
// role grants transition, so the roles a decision matched are the roles that
// counted for it.
func TestAuthorizationAndTransitionRulesSeeTheSameRoles(t *testing.T) {
	row := func(kind, id, workspace, role string) apppolicy.MembershipRow {
		return apppolicy.MembershipRow{ResourceType: kind, ResourceID: id, WorkspaceID: workspace, RoleKeys: []string{role}}
	}
	repo := scopedRepo()
	repo.memberships["u1"] = []apppolicy.MembershipRow{
		row("tenant", "", "", "tenant"),
		row("workspace", "w1", "", "workspace"), row("workspace", "w2", "", "other-workspace"),
		row("hierarchy_node", "n1", "w1", "parent-node"), row("hierarchy_node", "n2", "w1", "node"),
		row("hierarchy_node", "n9", "w1", "other-node"), row("hierarchy_node", "far", "w2", "far-node"),
		row("board", "b2", "w1", "board"), row("board", "b9", "w1", "other-board"),
	}
	for _, m := range repo.memberships["u1"] {
		repo.roles[m.RoleKeys[0]] = dpolicy.Role{Key: m.RoleKeys[0], Permissions: []string{"transition"}}
	}
	svc := apppolicy.NewService(repo)
	for _, tc := range []struct{ name, node, board, want string }{
		{"on a node", "n2", "", "tenant workspace parent-node node"},
		{"on the parent node", "n1", "", "tenant workspace parent-node"},
		{"on a board of the node", "", "b2", "tenant workspace parent-node node board"},
		{"on a board of another node", "", "b9", "tenant workspace other-node other-board"},
		{"on a board of no node", "", "b0", "tenant workspace"},
		{"on a node and another node's board", "n2", "b9", "tenant workspace parent-node node other-node other-board"},
		{"on no node or board", "", "", "tenant workspace parent-node node other-node board other-board"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := dpolicy.Resource{Type: "task", ID: "task-1", TenantID: "t1", AnyMembership: true, Attributes: map[string]any{"workspace_id": "w1"}}
			if tc.node != "" {
				res.NodeID = &tc.node
			}
			if tc.board != "" {
				res.BoardID = &tc.board
			}
			var authorized []string
			for _, m := range svc.Authorize(humanCtx("u1"), dpolicy.ActionTransition, "task", res).MatchedRules {
				authorized = append(authorized, strings.TrimPrefix(m, "role:"))
			}
			subject, err := svc.ResolveSubject(humanCtx("u1"), res)
			if err != nil {
				t.Fatal(err)
			}
			want := strings.Fields(tc.want)
			if !slices.Equal(authorized, want) {
				t.Errorf("authorization counts    %v\n                    want %v", authorized, want)
			}
			if !slices.Equal(subject.RoleKeys, want) {
				t.Errorf("transition rules count %v\n                    want %v", subject.RoleKeys, want)
			}
		})
	}
}

// A card that names only its board, seen by a tenant-wide viewer who is a
// member on the project node that owns the board: the transition permission and
// a role rule must both see the member role.
func TestTransitionRulesSeeTheRoleOnTheBoardsOwnerNode(t *testing.T) {
	repo := scopedRepo()
	repo.memberships["u1"] = []apppolicy.MembershipRow{
		tenantMembership("viewer"), {ResourceType: "hierarchy_node", ResourceID: "n2", WorkspaceID: "w1", RoleKeys: []string{"member"}},
	}
	repo.roles["member"] = roleMember()
	svc := apppolicy.NewService(repo)
	board := "b2"
	res := dpolicy.Resource{Type: "task", ID: "task-1", TenantID: "t1", BoardID: &board, AnyMembership: true, Attributes: map[string]any{"workspace_id": "w1"}}
	if d := svc.Authorize(humanCtx("u1"), dpolicy.ActionTransition, "task", res); !d.Allowed {
		t.Fatalf("control: the member role allows the transition: %+v", d)
	}
	subject, err := svc.ResolveSubject(humanCtx("u1"), res)
	if err != nil || !slices.Equal(subject.RoleKeys, []string{"viewer", "member"}) {
		t.Fatalf("transition rules see %v, %v, want viewer and member", subject.RoleKeys, err)
	}
}
