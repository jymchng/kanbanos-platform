// Package tag implements the classification engine (PRD 14): categories,
// hierarchical tags, bindings to tasks/entities/nodes, and tag search.
package tag

import (
	"context"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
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

	// TargetResource describes a tag target for authorization: the node and
	// board it is placed on, its creator and assignees. NotFound if the tenant
	// has no such target.
	TargetResource(ctx context.Context, tenantID, targetType, targetID string) (dpolicy.Resource, error)
}

// Service implements tag use cases.
type Service struct {
	repo     Repository
	enforcer apppolicy.Reader
}

func NewService(repo Repository, enforcer apppolicy.Reader) *Service {
	return &Service{repo: repo, enforcer: enforcer}
}

// requireConfigure authorizes changes to the tenant's tag vocabulary.
func (s *Service) requireConfigure(ctx context.Context, tenantID string) error {
	return apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionConfigure, "tag", tenantID)
}

// requireEditTarget authorizes tagging: it needs edit on the tagged resource.
func (s *Service) requireEditTarget(ctx context.Context, tenantID, targetType, targetID string) error {
	if err := validate.OneOf("target_type", targetType, string(dtag.TargetTask), string(dtag.TargetEntity), string(dtag.TargetHierarchyNode)); err != nil {
		return err
	}
	res, err := s.target(ctx, tenantID, targetType, targetID)
	if err != nil {
		return err
	}
	return apppolicy.Require(ctx, s.enforcer, dpolicy.ActionEdit, res)
}

// target finds a tagged record that the caller names. A card or node outside
// the caller's read scope is not found, exactly like one that does not exist.
func (s *Service) target(ctx context.Context, tenantID, targetType, targetID string) (dpolicy.Resource, error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return dpolicy.Resource{}, err
	}
	res, err := s.repo.TargetResource(ctx, tenantID, targetType, targetID)
	if err != nil {
		return dpolicy.Resource{}, err
	}
	workspaceID, _ := res.Attributes["workspace_id"].(string)
	place := func(id *string) string {
		if id == nil {
			return ""
		}
		return *id
	}
	switch dtag.TargetType(targetType) {
	case dtag.TargetTask:
		if !scope.Card(workspaceID, place(res.NodeID), place(res.BoardID)) {
			return dpolicy.Resource{}, apperrors.NotFound("task not found")
		}
	case dtag.TargetHierarchyNode:
		if !scope.Node(workspaceID, res.ID) {
			return dpolicy.Resource{}, apperrors.NotFound("hierarchy node not found")
		}
	}
	return res, nil
}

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
	if err := s.requireConfigure(ctx, idn.TenantID); err != nil {
		return nil, err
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
	if err := s.requireConfigure(ctx, idn.TenantID); err != nil {
		return nil, err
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

// TagTarget attaches a tag to a task, entity, or hierarchy node. Automations
// call it without an identity and are recorded as "system".
func (s *Service) TagTarget(ctx context.Context, tenantID, tagKey, targetType, targetID string) error {
	if err := s.requireEditTarget(ctx, tenantID, targetType, targetID); err != nil {
		return err
	}
	if _, err := s.repo.GetTag(ctx, tenantID, tagKey); err != nil {
		return err
	}
	b := &dtag.Binding{
		ID:         id.NewID(),
		TenantID:   tenantID,
		TagKey:     tagKey,
		TargetType: dtag.TargetType(targetType),
		TargetID:   targetID,
		CreatedBy:  appctx.ActorID(ctx),
		CreatedAt:  clock.Now(),
	}
	return s.repo.Bind(ctx, b)
}

// ErrNotTagged is returned by UntagTarget when the target and the tag exist but
// the target does not have the tag.
var ErrNotTagged = apperrors.NotFound("tag binding not found")

func (s *Service) UntagTarget(ctx context.Context, tenantID, tagKey, targetType, targetID string) error {
	if err := s.requireEditTarget(ctx, tenantID, targetType, targetID); err != nil {
		return err
	}
	err := s.repo.Unbind(ctx, tenantID, tagKey, targetType, targetID)
	if apperrors.Is(err, apperrors.CodeNotFound) {
		if _, err := s.repo.GetTag(ctx, tenantID, tagKey); err != nil {
			return err
		}
		return ErrNotTagged
	}
	return err
}

func (s *Service) TagsForTarget(ctx context.Context, tenantID, targetType, targetID string) ([]string, error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if !scope.All {
		// Whatever is no record has no tags, and neither has a hidden one.
		if _, err := s.target(ctx, tenantID, targetType, targetID); apperrors.Is(err, apperrors.CodeNotFound) {
			return []string{}, nil
		} else if err != nil {
			return nil, err
		}
	}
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
