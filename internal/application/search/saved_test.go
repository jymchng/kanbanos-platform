package search

import (
	"context"
	"testing"

	dsearch "github.com/kanbanos/platform/internal/domain/search"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

type fakeSavedRepo struct {
	rows map[string]*dsearch.SavedSearch
}

func newFakeSavedRepo() *fakeSavedRepo {
	return &fakeSavedRepo{rows: map[string]*dsearch.SavedSearch{}}
}

func (r *fakeSavedRepo) Create(_ context.Context, s *dsearch.SavedSearch) error {
	cp := *s
	r.rows[s.ID] = &cp
	return nil
}
func (r *fakeSavedRepo) Get(_ context.Context, tenantID, id string) (*dsearch.SavedSearch, error) {
	s, ok := r.rows[id]
	if !ok || s.TenantID != tenantID {
		return nil, apperrors.NotFound("saved search not found")
	}
	cp := *s
	return &cp, nil
}
func (r *fakeSavedRepo) List(_ context.Context, tenantID, ownerID string, _ pagination.PageRequest) ([]dsearch.SavedSearch, int64, error) {
	var out []dsearch.SavedSearch
	for _, s := range r.rows {
		if s.TenantID == tenantID && (s.OwnerID == ownerID || s.Shared) {
			out = append(out, *s)
		}
	}
	return out, int64(len(out)), nil
}
func (r *fakeSavedRepo) Update(_ context.Context, s *dsearch.SavedSearch) error {
	cp := *s
	r.rows[s.ID] = &cp
	return nil
}
func (r *fakeSavedRepo) Delete(_ context.Context, _, id string) error {
	delete(r.rows, id)
	return nil
}

func savedCtx(id string) context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: id, TenantID: "t1", Type: appctx.ActorHuman,
	})
}

func strPtr(s string) *string { return &s }

func TestSavedSearchLifecycle(t *testing.T) {
	repo := newFakeSavedRepo()
	svc := NewSavedService(repo)
	ctx := savedCtx("u1")

	saved, err := svc.Create(ctx, SavedSearchInput{
		Name: strPtr("My open bugs"), Query: strPtr(`type = bug AND state != done`),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if saved.OwnerID != "u1" || saved.Shared {
		t.Errorf("unexpected saved search: %+v", saved)
	}

	page, err := svc.List(ctx, "t1", pagination.PageRequest{})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("list = %+v, %v", page, err)
	}

	shared := true
	if _, err := svc.Update(ctx, "t1", saved.ID, SavedSearchInput{Shared: &shared}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := svc.Get(savedCtx("u2"), "t1", saved.ID); err != nil {
		t.Errorf("shared search must be readable by another user: %v", err)
	}
	if _, err := svc.Update(savedCtx("u2"), "t1", saved.ID, SavedSearchInput{}); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Errorf("non-owner update = %v, want forbidden", err)
	}
	if err := svc.Delete(ctx, "t1", saved.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := svc.Get(ctx, "t1", saved.ID); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("get after delete = %v, want not found", err)
	}
}

func TestSavedSearchRejectsInvalidQuery(t *testing.T) {
	svc := NewSavedService(newFakeSavedRepo())
	_, err := svc.Create(savedCtx("u1"), SavedSearchInput{
		Name: strPtr("broken"), Query: strPtr(`state = done OR priority = high`),
	})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Errorf("invalid query = %v, want validation", err)
	}
	// A bare phrase stays valid text search.
	if _, err := svc.Create(savedCtx("u1"), SavedSearchInput{
		Name: strPtr("text"), Query: strPtr("fix login"),
	}); err != nil {
		t.Errorf("plain text search rejected: %v", err)
	}
}

func TestSavedSearchVisibility(t *testing.T) {
	repo := newFakeSavedRepo()
	svc := NewSavedService(repo)
	private, err := svc.Create(savedCtx("u1"), SavedSearchInput{Name: strPtr("mine"), Query: strPtr("state = done")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(savedCtx("u2"), "t1", private.ID); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Errorf("private search for another user = %v, want forbidden", err)
	}
	if _, err := svc.Get(savedCtx("u2"), "other-tenant", private.ID); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("cross-tenant get = %v, want not found", err)
	}
}
