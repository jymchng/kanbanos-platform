package entity

import (
	"context"
	"testing"
	"time"

	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dentity "github.com/kanbanos/platform/internal/domain/entity"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// recordingRepo counts writes. Relationship r1 links inside -> outside.
type recordingRepo struct {
	*fakeRepo
	writes int
}

func (r *recordingRepo) UpsertType(context.Context, *dentity.EntityTypeDefinition) error {
	r.writes++
	return nil
}
func (r *recordingRepo) CreateEntity(context.Context, *dentity.Entity) error { r.writes++; return nil }
func (r *recordingRepo) UpdateEntity(context.Context, *dentity.Entity) error { r.writes++; return nil }
func (r *recordingRepo) ArchiveEntity(context.Context, string, string, time.Time) error {
	r.writes++
	return nil
}
func (r *recordingRepo) RestoreEntity(context.Context, string, string) error { r.writes++; return nil }
func (r *recordingRepo) CreateRelationship(context.Context, *dentity.RelationshipInstance) error {
	r.writes++
	return nil
}
func (r *recordingRepo) GetRelationship(_ context.Context, _, relID string) (*dentity.RelationshipInstance, error) {
	return &dentity.RelationshipInstance{ID: relID, TenantID: "t1", SourceID: "inside", TargetID: "outside"}, nil
}
func (r *recordingRepo) DeleteRelationship(context.Context, string, string) error {
	r.writes++
	return nil
}

func TestEntityWriteAuthorization(t *testing.T) {
	node := func(id string) *string { return &id }
	create := func(n *string) func(*Service, context.Context) error {
		return func(s *Service, ctx context.Context) error {
			_, err := s.CreateEntity(ctx, EntityInput{TypeKey: "doc", Title: "Doc", HierarchyNodeID: n})
			return err
		}
	}
	update := func(id string) func(*Service, context.Context) error {
		return func(s *Service, ctx context.Context) error {
			_, err := s.Update(ctx, "t1", id, EntityInput{Title: "New"})
			return err
		}
	}
	relate := func(from, to string) func(*Service, context.Context) error {
		return func(s *Service, ctx context.Context) error {
			_, err := s.CreateRelationship(ctx, RelationshipInput{DefKey: "uses", SourceID: from, TargetID: to})
			return err
		}
	}
	archive := func(s *Service, ctx context.Context) error { return s.Archive(ctx, "t1", "inside") }
	restore := func(s *Service, ctx context.Context) error { return s.Restore(ctx, "t1", "inside") }
	unrelate := func(s *Service, ctx context.Context) error { return s.DeleteRelationship(ctx, "t1", "r1") }
	upsertType := func(s *Service, ctx context.Context) error {
		_, err := s.UpsertType(ctx, EntityTypeInput{Key: "doc", Name: "Doc"})
		return err
	}

	for _, tc := range []struct {
		name            string
		write           func(*Service, context.Context) error
		allowed, denied []string
	}{
		{"UpsertType", upsertType, []string{"tenant_admin"}, []string{"viewer", "member", "tenant_admin@p1"}},
		{"CreateEntity", create(node("c1")), []string{"tenant_admin", "member", "member@p1", "member@c1"}, []string{"viewer", "agent_worker", "viewer@p1", "member@p2"}},
		{"CreateEntity unplaced", create(nil), []string{"member", "member@p2"}, []string{"viewer"}},
		{"Update", update("inside"), []string{"tenant_admin", "member", "member@p1"}, []string{"viewer", "member@p2"}},
		{"Update elsewhere", update("outside"), []string{"member@p2"}, []string{"member@p1"}},
		{"Archive", archive, []string{"tenant_admin", "tenant_admin@p1"}, []string{"viewer", "member", "tenant_admin@p2"}},
		{"Restore", restore, []string{"tenant_admin", "tenant_admin@p1"}, []string{"viewer", "member", "tenant_admin@p2"}},
		{"CreateRelationship", relate("inside", "loose"), []string{"member", "member@p1"}, []string{"viewer", "member@p2"}},
		{"CreateRelationship to an invisible target", relate("inside", "outside"), []string{"member"}, []string{"member@p1", "member@p2"}},
		{"DeleteRelationship", unrelate, []string{"tenant_admin", "member", "member@p1"}, []string{"viewer", "member@p2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := newFakeRepo()
			base.types["doc"] = &dentity.EntityTypeDefinition{Key: "doc"}
			base.entities["inside"] = &dentity.Entity{ID: "inside", TenantID: "t1", TypeKey: "doc", HierarchyNodeID: node("c1")}
			base.entities["outside"] = &dentity.Entity{ID: "outside", TenantID: "t1", TypeKey: "doc", HierarchyNodeID: node("p2")}
			base.entities["loose"] = &dentity.Entity{ID: "loose", TenantID: "t1", TypeKey: "doc"}
			repo := &recordingRepo{fakeRepo: base}
			svc := NewService(repo, policytest.New(map[string]string{"c1": "p1"}))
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
