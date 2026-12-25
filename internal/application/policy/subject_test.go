package policy_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func TestResolveSubjectCountsOnlyCoveringMemberships(t *testing.T) {
	row := func(kind, id, role string) apppolicy.MembershipRow {
		return apppolicy.MembershipRow{ResourceType: kind, ResourceID: id, RoleKeys: []string{role}}
	}
	repo := &fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{"u1": {
			row("tenant", "", "tenant_role"),
			row("workspace", "w1", "workspace_role"), row("workspace", "w2", "other_workspace"),
			row("hierarchy_node", "n1", "node_role"), row("hierarchy_node", "root", "ancestor_role"), row("hierarchy_node", "n2", "other_node"),
			row("board", "b1", "board_role"), row("board", "b2", "other_board"),
			row("tenant", "", "deleted_role"),
		}},
		roles:     map[string]dpolicy.Role{},
		ancestors: map[string][]string{"n1": {"root"}},
		caps:      map[string][]string{"u1": {"review"}},
		places:    map[string]apppolicy.Placement{"b1": {BoardID: "b1", WorkspaceID: "w1"}},
	}
	for _, k := range []string{"tenant_role", "workspace_role", "other_workspace", "node_role", "ancestor_role", "other_node", "board_role", "other_board"} {
		repo.roles[k] = dpolicy.Role{Key: k}
	}
	svc := apppolicy.NewService(repo)
	node, board := "n1", "b1"

	got, err := svc.ResolveSubject(humanCtx("u1"), dpolicy.Resource{TenantID: "t1", NodeID: &node, BoardID: &board,
		Attributes: map[string]any{"workspace_id": "w1"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"tenant_role", "workspace_role", "node_role", "ancestor_role", "board_role"}
	if !slices.Equal(got.RoleKeys, want) || !slices.Equal(got.Capabilities, []string{"review"}) || got.ID != "u1" {
		t.Fatalf("subject = %+v, want roles %v", got, want)
	}

	// A task on no node or board, in an unknown workspace: tenant roles only.
	got, err = svc.ResolveSubject(humanCtx("u1"), dpolicy.Resource{TenantID: "t1"})
	if err != nil || !slices.Equal(got.RoleKeys, []string{"tenant_role"}) {
		t.Fatalf("subject = %+v, %v, want only tenant_role", got, err)
	}
	if _, err := svc.ResolveSubject(context.Background(), dpolicy.Resource{TenantID: "t1"}); !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Fatalf("without an identity: err = %v, want unauthorized", err)
	}
}

type brokenCaps struct{ *fakePolicyRepo }

func (brokenCaps) ProfileCapabilities(context.Context, string, string) ([]string, error) {
	return nil, errors.New("db down")
}

func TestResolveSubjectReportsReadErrors(t *testing.T) {
	svc := apppolicy.NewService(brokenCaps{&fakePolicyRepo{}})
	if _, err := svc.ResolveSubject(humanCtx("u1"), dpolicy.Resource{TenantID: "t1"}); err == nil {
		t.Fatal("an unreadable capability set must be an error, not an empty set")
	}
}
