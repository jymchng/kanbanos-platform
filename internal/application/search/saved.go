package search

import (
	"context"
	"strings"

	dsearch "github.com/kanbanos/platform/internal/domain/search"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// SavedRepository abstracts saved-search persistence.
type SavedRepository interface {
	Create(ctx context.Context, s *dsearch.SavedSearch) error
	Get(ctx context.Context, tenantID, searchID string) (*dsearch.SavedSearch, error)
	// List returns the caller's searches plus every shared one in the tenant.
	List(ctx context.Context, tenantID, ownerID string, page pagination.PageRequest) ([]dsearch.SavedSearch, int64, error)
	Update(ctx context.Context, s *dsearch.SavedSearch) error
	Delete(ctx context.Context, tenantID, searchID string) error
}

// SavedService implements saved card queries.
type SavedService struct {
	repo SavedRepository
}

func NewSavedService(repo SavedRepository) *SavedService { return &SavedService{repo: repo} }

// SavedSearchInput is the validated create/update payload.
type SavedSearchInput struct {
	Name   *string `json:"name"`
	Query  *string `json:"query"`
	Shared *bool   `json:"shared"`
}

func validateSavedQuery(query string) error {
	if !dtask.LooksStructuredQuery(query) {
		return nil // a plain phrase is the legacy text search
	}
	if _, err := dtask.ParseQuery(query); err != nil {
		return apperrors.Validation("%v", err)
	}
	return nil
}

func (s *SavedService) requireOwner(ctx context.Context, tenantID, searchID string) (*dsearch.SavedSearch, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	saved, err := s.repo.Get(ctx, tenantID, searchID)
	if err != nil {
		return nil, err
	}
	if saved.OwnerID != idn.ID {
		return nil, apperrors.Forbidden("forbidden: only the owner can change this saved search")
	}
	return saved, nil
}

func (s *SavedService) Create(ctx context.Context, in SavedSearchInput) (*dsearch.SavedSearch, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if in.Name == nil || in.Query == nil {
		return nil, apperrors.Validation("name and query are required")
	}
	name := strings.TrimSpace(*in.Name)
	query := strings.TrimSpace(*in.Query)
	if name == "" || len(name) > 80 {
		return nil, apperrors.Validation("name must be 1-80 characters")
	}
	if query == "" || len(query) > 4000 {
		return nil, apperrors.Validation("query must be 1-4000 characters")
	}
	if err := validateSavedQuery(query); err != nil {
		return nil, err
	}
	now := clock.Now()
	saved := &dsearch.SavedSearch{
		ID: id.NewID(), TenantID: idn.TenantID, OwnerID: idn.ID,
		Name: name, Query: query, Shared: in.Shared != nil && *in.Shared,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.repo.Create(ctx, saved); err != nil {
		return nil, err
	}
	return saved, nil
}

func (s *SavedService) List(ctx context.Context, tenantID string, page pagination.PageRequest) (pagination.Page[dsearch.SavedSearch], error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return pagination.Page[dsearch.SavedSearch]{}, apperrors.Unauthorized("authentication required")
	}
	items, total, err := s.repo.List(ctx, tenantID, idn.ID, page.Normalize())
	if err != nil {
		return pagination.Page[dsearch.SavedSearch]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

func (s *SavedService) Get(ctx context.Context, tenantID, searchID string) (*dsearch.SavedSearch, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	saved, err := s.repo.Get(ctx, tenantID, searchID)
	if err != nil {
		return nil, err
	}
	if saved.OwnerID != idn.ID && !saved.Shared {
		return nil, apperrors.Forbidden("forbidden: this saved search is not shared")
	}
	return saved, nil
}

func (s *SavedService) Update(ctx context.Context, tenantID, searchID string, in SavedSearchInput) (*dsearch.SavedSearch, error) {
	saved, err := s.requireOwner(ctx, tenantID, searchID)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || len(name) > 80 {
			return nil, apperrors.Validation("name must be 1-80 characters")
		}
		saved.Name = name
	}
	if in.Query != nil {
		query := strings.TrimSpace(*in.Query)
		if query == "" || len(query) > 4000 {
			return nil, apperrors.Validation("query must be 1-4000 characters")
		}
		if err := validateSavedQuery(query); err != nil {
			return nil, err
		}
		saved.Query = query
	}
	if in.Shared != nil {
		saved.Shared = *in.Shared
	}
	saved.UpdatedAt = clock.Now()
	if err := s.repo.Update(ctx, saved); err != nil {
		return nil, err
	}
	return saved, nil
}

func (s *SavedService) Delete(ctx context.Context, tenantID, searchID string) error {
	if _, err := s.requireOwner(ctx, tenantID, searchID); err != nil {
		return err
	}
	return s.repo.Delete(ctx, tenantID, searchID)
}
