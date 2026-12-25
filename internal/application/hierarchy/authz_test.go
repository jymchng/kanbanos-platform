package hierarchy_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	apphierarchy "github.com/kanbanos/platform/internal/application/hierarchy"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dhierarchy "github.com/kanbanos/platform/internal/domain/hierarchy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

type recordingHierarchyRepo struct {
	*fakeHierarchyRepo
	writes int
}

func (r *recordingHierarchyRepo) ReplaceSchemaArtifacts(context.Context, string, string, []dhierarchy.NodeType, []dhierarchy.RelationshipRule) error {
	r.writes++
	return nil
}
func (r *recordingHierarchyRepo) CreateNode(context.Context, *dhierarchy.Node) error {
	r.writes++
	return nil
}
func (r *recordingHierarchyRepo) UpdateNodeMeta(context.Context, *dhierarchy.Node) error {
	r.writes++
	return nil
}
func (r *recordingHierarchyRepo) ArchiveNode(context.Context, string, string, time.Time) error {
	r.writes++
	return nil
}
func (r *recordingHierarchyRepo) RestoreNode(context.Context, string, string) error {
	r.writes++
	return nil
}
func (r *recordingHierarchyRepo) MoveSubtree(context.Context, string, string, *string, string, string, int) error {
	r.writes++
	return nil
}
func (r *recordingHierarchyRepo) AddNodeRelationship(context.Context, dhierarchy.NodeRelationship) error {
	r.writes++
	return nil
}

// Tree of the fixture: f1 > {p1 > {b1, b2}, p2 > {f2, g3}}.
func TestHierarchyWriteAuthorization(t *testing.T) {
	type call = func(*apphierarchy.Service, context.Context) error
	create := func(typeKey string, parent *string) call {
		return func(s *apphierarchy.Service, ctx context.Context) error {
			_, err := s.CreateNode(ctx, "t1", "u", apphierarchy.CreateNodeInput{WorkspaceID: "w1", SchemaID: "schema1", NodeTypeKey: typeKey, Name: "N", ParentID: parent})
			return err
		}
	}
	move := func(node string, parent *string) call {
		return func(s *apphierarchy.Service, ctx context.Context) error {
			_, err := s.MoveNode(ctx, "t1", node, apphierarchy.MoveInput{NewParentID: parent})
			return err
		}
	}
	update := func(s *apphierarchy.Service, ctx context.Context) error {
		_, err := s.UpdateNode(ctx, "t1", "b1", apphierarchy.UpdateNodeInput{Name: ptr("New")})
		return err
	}
	archive := func(s *apphierarchy.Service, ctx context.Context) error { return s.ArchiveNode(ctx, "t1", "b1") }
	restore := func(s *apphierarchy.Service, ctx context.Context) error { return s.RestoreNode(ctx, "t1", "b1") }
	relate := func(from, to string) call {
		return func(s *apphierarchy.Service, ctx context.Context) error {
			_, err := s.AddNodeRelationship(ctx, "t1", "u", apphierarchy.NodeRelationshipInput{FromNodeID: from, ToNodeID: to, RelType: "related_to"})
			return err
		}
	}

	for _, tc := range []struct {
		name            string
		write           call
		allowed, denied []string
	}{
		{"CreateNode", create("board", ptr("p1")), []string{"tenant_admin", "member", "member@p1", "member@f1"}, []string{"viewer", "agent_worker", "viewer@p1", "member@p2", "member@b1"}},
		{"CreateNode at the root", create("federation", nil), []string{"tenant_admin", "member"}, []string{"viewer", "tenant_admin@f1"}},
		{"UpdateNode", update, []string{"tenant_admin", "member", "member@b1", "member@p1"}, []string{"viewer", "member@p2"}},
		{"ArchiveNode", archive, []string{"tenant_admin", "tenant_admin@p1"}, []string{"viewer", "member", "tenant_admin@p2"}},
		{"RestoreNode", restore, []string{"tenant_admin", "tenant_admin@p1"}, []string{"viewer", "member", "tenant_admin@p2"}},
		{"MoveNode", move("b1", ptr("p2")), []string{"tenant_admin", "member", "member@f1"}, []string{"viewer", "member@p1", "member@p2"}},
		{"MoveNode to the root", move("f2", nil), []string{"tenant_admin", "member"}, []string{"viewer", "tenant_admin@f1"}},
		{"AddNodeRelationship", relate("b1", "b2"), []string{"member", "member@p1"}, []string{"viewer", "member@p2", "member@b2"}},
		{"AddNodeRelationship to an invisible node", relate("b1", "g3"), []string{"member"}, []string{"member@p1", "member@p2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, _ := newHierarchyFixture()
			repo := &recordingHierarchyRepo{fakeHierarchyRepo: base}
			svc := apphierarchy.NewService(repo, policytest.New(map[string]string{
				"p1": "f1", "p2": "f1", "b1": "p1", "b2": "p1", "f2": "p2", "g3": "p2",
			}), &recordedEvents{})
			for _, who := range tc.denied {
				if err := tc.write(svc, policytest.Context(who)); !apperrors.Is(err, apperrors.CodeForbidden) {
					t.Errorf("%s: err = %v, want forbidden", who, err)
				}
			}
			if repo.writes != 0 {
				t.Fatalf("refused calls wrote %d times", repo.writes)
			}
			for _, who := range tc.allowed {
				if err := tc.write(svc, policytest.Context(who)); err != nil {
					t.Errorf("%s: %v", who, err)
				}
			}
			if repo.writes != len(tc.allowed) {
				t.Errorf("writes = %d, want %d", repo.writes, len(tc.allowed))
			}
		})
	}
}

func TestSyncSchemaRunsAsPublicationHook(t *testing.T) {
	base, _ := newHierarchyFixture()
	repo := &recordingHierarchyRepo{fakeHierarchyRepo: base}
	svc := apphierarchy.NewService(repo, policytest.New(nil), &recordedEvents{})
	if err := svc.SyncSchema(context.Background(), "t1", "schema1", json.RawMessage(`{"name":"S","node_types":[]}`)); err != nil || repo.writes != 1 {
		t.Fatalf("SyncSchema: err = %v, writes = %d", err, repo.writes)
	}
}
