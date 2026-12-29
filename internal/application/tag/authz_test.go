package tag_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/kanbanos/platform/internal/application/policy/policytest"
	apptag "github.com/kanbanos/platform/internal/application/tag"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtag "github.com/kanbanos/platform/internal/domain/tag"
	dtask "github.com/kanbanos/platform/internal/domain/task"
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
		{"TagTarget by board", bind("entity", "on-board"), []string{"member", "member@board:b1"}, []string{"viewer", "member@board:b2", "member@p1"}},
		{"TagTarget entity", bind("entity", "on-node"), []string{"member", "member@p1"}, []string{"viewer", "agent_worker", "member@p2", "member@board:b1"}},
		{"TagTarget node", bind("hierarchy_node", "on-node"), []string{"member", "member@c1"}, []string{"viewer", "member@p2"}},
		{"UntagTarget", unbind("entity", "on-node"), []string{"member", "member@p1"}, []string{"viewer", "member@p2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeTagRepo{}
			svc := apptag.NewService(repo, policytest.New(map[string]string{"c1": "p1"}), nil)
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

// cardTags is one card, "card", with its tags.
type cardTags struct{ tags []string }

func (c *cardTags) Get(_ context.Context, _, id string) (*dtask.Task, error) {
	if id != "card" {
		return nil, apperrors.NotFound("task not found")
	}
	return &dtask.Task{ID: id, Tags: c.tags}, nil
}
func (c *cardTags) AddTag(_ context.Context, _, _, tag string) error {
	c.tags = append(c.tags, tag)
	return nil
}
func (c *cardTags) RemoveTag(_ context.Context, _, _, tag string) (bool, error) {
	n := len(c.tags)
	c.tags = slices.DeleteFunc(c.tags, func(other string) bool { return other == tag })
	return len(c.tags) < n, nil
}

// Tags of a card are its own; there is no second place for them.
func TestTagsOfACardAreOnTheCard(t *testing.T) {
	repo, cards, ctx := &fakeTagRepo{}, &cardTags{tags: []string{"typed"}}, policytest.Context("member")
	svc := apptag.NewService(repo, policytest.New(nil), cards)
	if err := svc.TagTarget(ctx, "t1", "go", "task", "card"); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.TagsForTarget(ctx, "t1", "task", "card"); err != nil || !slices.Equal(got, []string{"typed", "go"}) {
		t.Errorf("tags = %v, %v, want typed and go", got, err)
	}
	if got, err := svc.TagsForTarget(ctx, "t1", "task", "other"); err != nil || got == nil || len(got) != 0 {
		t.Errorf("tags of an unknown card = %v, %v, want none", got, err)
	}
	if err := svc.UntagTarget(ctx, "t1", "typed", "task", "card"); err != nil {
		t.Fatal(err)
	}
	if err := svc.UntagTarget(ctx, "t1", "typed", "task", "card"); !errors.Is(err, apptag.ErrNotTagged) {
		t.Errorf("remove a tag the card lacks = %v, want ErrNotTagged", err)
	}
	if repo.writes != 0 {
		t.Errorf("%d bindings written for a card, want none", repo.writes)
	}
}

func TestUnknownTagTarget(t *testing.T) {
	svc := apptag.NewService(&fakeTagRepo{}, policytest.New(nil), nil)
	if err := svc.TagTarget(context.Background(), "t1", "go", "entity", "missing"); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("missing target: err = %v, want not found", err)
	}
	if err := svc.TagTarget(context.Background(), "t1", "go", "tenant", "t1"); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Errorf("unknown target type: err = %v, want validation", err)
	}
}
