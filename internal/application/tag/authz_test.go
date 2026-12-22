package tag_test

import (
	"context"
	"testing"

	"github.com/kanbanos/platform/internal/application/policy/policytest"
	apptag "github.com/kanbanos/platform/internal/application/tag"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtag "github.com/kanbanos/platform/internal/domain/tag"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

type fakeTagRepo struct {
	apptag.Repository
	writes int
	bound  *dtag.Binding
}

func (r *fakeTagRepo) CreateCategory(context.Context, *dtag.Category) error { r.writes++; return nil }
func (r *fakeTagRepo) UpsertTag(context.Context, *dtag.Tag) error           { r.writes++; return nil }
func (r *fakeTagRepo) GetTag(_ context.Context, _, key string) (*dtag.Tag, error) {
	return &dtag.Tag{Key: key}, nil
}
func (r *fakeTagRepo) Bind(_ context.Context, b *dtag.Binding) error {
	r.writes++
	r.bound = b
	return nil
}
func (r *fakeTagRepo) Unbind(context.Context, string, string, string, string) error {
	r.writes++
	return nil
}
func (r *fakeTagRepo) TargetResource(_ context.Context, tenantID, targetType, id string) (dpolicy.Resource, error) {
	node, board := "c1", "b1"
	res := dpolicy.Resource{Type: targetType, ID: id, TenantID: tenantID}
	switch id {
	case "on-node":
		res.NodeID = &node
	case "on-board":
		res.BoardID = &board
	default:
		return res, apperrors.NotFound("%s not found", targetType)
	}
	return res, nil
}

func TestTagWriteAuthorization(t *testing.T) {
	type call = func(*apptag.Service, context.Context) error
	bind := func(typ, id string) call {
		return func(s *apptag.Service, ctx context.Context) error { return s.TagTarget(ctx, "t1", "go", typ, id) }
	}
	unbind := func(typ, id string) call {
		return func(s *apptag.Service, ctx context.Context) error { return s.UntagTarget(ctx, "t1", "go", typ, id) }
	}
	for _, tc := range []struct {
		name            string
		write           call
		allowed, denied []string
	}{
		{"CreateCategory", func(s *apptag.Service, ctx context.Context) error {
			_, err := s.CreateCategory(ctx, apptag.CreateCategoryInput{Key: "kk", Name: "K"})
			return err
		}, []string{"tenant_admin"}, []string{"viewer", "member", "tenant_admin@p1"}},
		{"UpsertTag", func(s *apptag.Service, ctx context.Context) error {
			_, err := s.UpsertTag(ctx, apptag.UpsertTagInput{Key: "kk", Name: "K"})
			return err
		}, []string{"tenant_admin"}, []string{"viewer", "member", "tenant_admin@p1"}},
		{"TagTarget by node", bind("task", "on-node"), []string{"member", "member@p1"}, []string{"viewer", "agent_worker", "member@p2", "member@board:b1"}},
		{"TagTarget by board", bind("task", "on-board"), []string{"member", "member@board:b1"}, []string{"viewer", "member@board:b2", "member@p1"}},
		{"TagTarget entity", bind("entity", "on-node"), []string{"member", "member@p1"}, []string{"viewer", "member@p2"}},
		{"TagTarget node", bind("hierarchy_node", "on-node"), []string{"member", "member@c1"}, []string{"viewer", "member@p2"}},
		{"UntagTarget", unbind("task", "on-node"), []string{"member", "member@p1"}, []string{"viewer", "member@p2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeTagRepo{}
			svc := apptag.NewService(repo, policytest.New(map[string]string{"c1": "p1"}))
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

// The worker's automation executor tags tasks without an identity.
func TestTagTargetWithoutIdentityIsTheSystem(t *testing.T) {
	repo := &fakeTagRepo{}
	svc := apptag.NewService(repo, policytest.New(nil))
	if err := svc.TagTarget(context.Background(), "t1", "go", "task", "on-board"); err != nil {
		t.Fatalf("TagTarget: %v", err)
	}
	if repo.bound == nil || repo.bound.CreatedBy != "system" {
		t.Fatalf("binding = %+v, want created by system", repo.bound)
	}
	if err := svc.UntagTarget(context.Background(), "t1", "go", "task", "on-board"); err != nil {
		t.Fatalf("UntagTarget: %v", err)
	}
	if err := svc.TagTarget(context.Background(), "t1", "go", "task", "missing"); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("missing target: err = %v, want not found", err)
	}
	if err := svc.TagTarget(context.Background(), "t1", "go", "tenant", "t1"); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Errorf("unknown target type: err = %v, want validation", err)
	}
}
