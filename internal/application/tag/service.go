// Package tag implements the classification engine (PRD 14): categories,
// hierarchical tags, bindings to tasks/entities/nodes, and tag search.
package tag

import (
	"context"
	"time"

	dtag "github.com/kanbanos/platform/internal/domain/tag"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// Repository abstracts tag persistence.
type Repository interface {
	CreateCategory(ctx context.Context, c *dtag.Category) error
	ListCategories(ctx context.Context, tenantID string) ([]dtag.Category, error)

	UpsertTag(ctx context.Context, t *dtag.Tag) error
	GetTag(ctx context.Context, tenantID, key string) (*dtag.Tag, error)
	ListTags(ctx context.Context, tenantID string, categoryKey string, page pagination.PageRequest) ([]dtag.Tag, int64, error)
	SearchTags(ctx context.Context, tenantID, query string, page pagination.PageRequest) ([]dtag.Tag, int64, error)

	Bind(ctx context.Context, b *dtag.Binding) error
	Unbind(ctx context.Context, tenantID, tagKey, targetType, targetID string) error
	ListBindingsForTarget(ctx context.Context, tenantID, targetType, targetID string) ([]dtag.Binding, error)
	ListBindingsForTag(ctx context.Context, tenantID, tagKey string, page pagination.PageRequest) ([]dtag.Binding, int64, error)
}

// Service implements tag use cases.
type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service { return &Service{repo: repo} }

type CreateCategoryInput struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (s *Service) CreateCategory(ctx context.Context, in CreateCategoryInput) (*dtag.Category, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := validate.StableKey("key", in.Key); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	c := &dtag.Category{
		ID:          id.NewID(),
		TenantID:    idn.TenantID,
		Key:         in.Key,
		Name:        in.Name,
		Description: in.Description,
		CreatedAt:   clock.Now(),
	}
	if err := s.repo.CreateCategory(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Service) ListCategories(ctx context.Context, tenantID string) ([]dtag.Category, error) {
	return s.repo.ListCategories(ctx, tenantID)
}

type UpsertTagInput struct {
	WorkspaceID *string `json:"workspace_id"`
	Key         string  `json:"key"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Color       string  `json:"color"`
	Icon        string  `json:"icon"`
	CategoryKey string  `json:"category_key"`
	ParentKey   *string `json:"parent_key"`
}

// UpsertTag creates or updates a tag; tags support hierarchical nesting via
// ParentKey (PRD 14.3).
func (s *Service) UpsertTag(ctx context.Context, in UpsertTagInput) (*dtag.Tag, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := validate.StableKey("key", in.Key); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	if in.ParentKey != nil && *in.ParentKey == in.Key {
		return nil, apperrors.Validation("a tag cannot be its own parent")
	}
	if in.ParentKey != nil {
		if _, err := s.repo.GetTag(ctx, idn.TenantID, *in.ParentKey); err != nil {
			return nil, err
		}
	}
	t := &dtag.Tag{
		ID:          id.NewID(),
		TenantID:    idn.TenantID,
		WorkspaceID: in.WorkspaceID,
		Key:         in.Key,
		Name:        in.Name,
		Description: in.Description,
		Color:       in.Color,
		Icon:        in.Icon,
		CategoryKey: in.CategoryKey,
		ParentKey:   in.ParentKey,
		CreatedAt:   clock.Now(),
	}
	if err := s.repo.UpsertTag(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Service) ListTags(ctx context.Context, tenantID, categoryKey string, page pagination.PageRequest) (pagination.Page[dtag.Tag], error) {
	items, total, err := s.repo.ListTags(ctx, tenantID, categoryKey, page.Normalize())
	if err != nil {
		return pagination.Page[dtag.Tag]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

func (s *Service) Search(ctx context.Context, tenantID, query string, page pagination.PageRequest) (pagination.Page[dtag.Tag], error) {
	items, total, err := s.repo.SearchTags(ctx, tenantID, query, page.Normalize())
	if err != nil {
		return pagination.Page[dtag.Tag]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// TagTarget attaches a tag to a task, entity, or hierarchy node.
func (s *Service) TagTarget(ctx context.Context, tenantID, tagKey, targetType, targetID string) error {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return apperrors.Unauthorized("authentication required")
	}
	if _, err := s.repo.GetTag(ctx, tenantID, tagKey); err != nil {
		return err
	}
	if err := validate.OneOf("target_type", targetType, string(dtag.TargetTask), string(dtag.TargetEntity), string(dtag.TargetHierarchyNode)); err != nil {
		return err
	}
	b := &dtag.Binding{
		ID:         id.NewID(),
		TenantID:   tenantID,
		TagKey:     tagKey,
		TargetType: dtag.TargetType(targetType),
		TargetID:   targetID,
		CreatedBy:  idn.ID,
		CreatedAt:  clock.Now(),
	}
	return s.repo.Bind(ctx, b)
}

func (s *Service) UntagTarget(ctx context.Context, tenantID, tagKey, targetType, targetID string) error {
	return s.repo.Unbind(ctx, tenantID, tagKey, targetType, targetID)
}

func (s *Service) TagsForTarget(ctx context.Context, tenantID, targetType, targetID string) ([]string, error) {
	bindings, err := s.repo.ListBindingsForTarget(ctx, tenantID, targetType, targetID)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(bindings))
	for _, b := range bindings {
		keys = append(keys, b.TagKey)
	}
	return keys, nil
}

var _ = time.Now // keep time import for future scheduling extensions
