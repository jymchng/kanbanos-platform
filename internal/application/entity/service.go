// Package entity implements the configurable entity engine (PRD 10):
// entity types with custom attribute schemas, entity instances with
// validated JSONB attributes, and typed relationships.
package entity

import (
	"context"
	"encoding/json"
	"time"

	dentity "github.com/kanbanos/platform/internal/domain/entity"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// Repository abstracts entity persistence.
type Repository interface {
	UpsertType(ctx context.Context, t *dentity.EntityTypeDefinition) error
	GetType(ctx context.Context, tenantID, key string) (*dentity.EntityTypeDefinition, error)
	ListTypes(ctx context.Context, tenantID string, page pagination.PageRequest) ([]dentity.EntityTypeDefinition, int64, error)

	CreateEntity(ctx context.Context, e *dentity.Entity) error
	GetEntity(ctx context.Context, tenantID, entityID string) (*dentity.Entity, error)
	UpdateEntity(ctx context.Context, e *dentity.Entity) error
	ArchiveEntity(ctx context.Context, tenantID, entityID string, at time.Time) error
	RestoreEntity(ctx context.Context, tenantID, entityID string) error
	ListEntities(ctx context.Context, tenantID string, f Filter, page pagination.PageRequest) ([]dentity.Entity, int64, error)

	CreateRelationship(ctx context.Context, r *dentity.RelationshipInstance) error
	ListRelationships(ctx context.Context, tenantID, entityID string) ([]dentity.RelationshipInstance, error)
	DeleteRelationship(ctx context.Context, tenantID, relID string) error
}

// Filter narrows entity listings; attribute-based filtering uses a JSON
// containment expression over the attributes column.
type Filter struct {
	WorkspaceID string          `json:"workspace_id"`
	TypeKey     string          `json:"type_key"`
	NodeID      *string         `json:"node_id"`
	Search      string          `json:"search"`
	Attributes  json.RawMessage `json:"attributes"` // JSONB containment filter
	Status      string          `json:"status"`
}

// Service implements entity use cases.
type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service { return &Service{repo: repo} }

// EntityTypeInput is the input for entity type definition.
type EntityTypeInput struct {
	WorkspaceID        *string                       `json:"workspace_id"`
	Key                string                        `json:"key"`
	Name               string                        `json:"name"`
	Description        string                        `json:"description"`
	Icon               string                        `json:"icon"`
	Color              string                        `json:"color"`
	IsHierarchyBound   bool                          `json:"is_hierarchy_bound"`
	BoundNodeTypes     []string                      `json:"bound_node_types"`
	Attributes         []dentity.AttributeDefinition `json:"attributes"`
	DefaultPermissions []string                      `json:"default_permissions"`
	LifecycleStatuses  []string                      `json:"lifecycle_statuses"`
	DisplayConfig      map[string]any                `json:"display_config"`
}

// UpsertType defines or updates an entity type. No database migration is
// required: attributes are schema-validated JSONB (PRD 2.3).
func (s *Service) UpsertType(ctx context.Context, in EntityTypeInput) (*dentity.EntityTypeDefinition, error) {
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
	if err := validateAttributesSchema(in.Attributes); err != nil {
		return nil, err
	}
	now := clock.Now()
	t := &dentity.EntityTypeDefinition{
		ID:                 id.NewID(),
		TenantID:           idn.TenantID,
		WorkspaceID:        in.WorkspaceID,
		Key:                in.Key,
		Name:               in.Name,
		Description:        in.Description,
		Icon:               in.Icon,
		Color:              in.Color,
		IsHierarchyBound:   in.IsHierarchyBound,
		BoundNodeTypes:     in.BoundNodeTypes,
		Attributes:         in.Attributes,
		DefaultPermissions: in.DefaultPermissions,
		LifecycleStatuses:  in.LifecycleStatuses,
		DisplayConfig:      in.DisplayConfig,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if err := s.repo.UpsertType(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

// validateAttributesSchema checks attribute definitions: unique keys, valid
// types, select options present for select fields.
func validateAttributesSchema(attrs []dentity.AttributeDefinition) error {
	keys := map[string]bool{}
	for i, a := range attrs {
		if err := validate.StableKey("attributes["+itoa(i)+"].key", a.Key); err != nil {
			return err
		}
		if keys[a.Key] {
			return apperrors.Validation("attribute key %q is duplicated", a.Key)
		}
		keys[a.Key] = true
		if !a.Type.Valid() {
			return apperrors.Validation("attribute %q has unsupported type %q", a.Key, string(a.Type))
		}
		if (a.Type == dentity.TypeSingleSel || a.Type == dentity.TypeMultiSel) && len(a.Options) == 0 {
			return apperrors.Validation("attribute %q requires at least one option", a.Key)
		}
	}
	return nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	pos := len(buf)
	for n > 0 {
		pos--
		buf[pos] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[pos:])
}

func (s *Service) GetType(ctx context.Context, tenantID, key string) (*dentity.EntityTypeDefinition, error) {
	return s.repo.GetType(ctx, tenantID, key)
}

func (s *Service) ListTypes(ctx context.Context, tenantID string, page pagination.PageRequest) (pagination.Page[dentity.EntityTypeDefinition], error) {
	items, total, err := s.repo.ListTypes(ctx, tenantID, page.Normalize())
	if err != nil {
		return pagination.Page[dentity.EntityTypeDefinition]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// EntityInput is the input for entity creation.
type EntityInput struct {
	WorkspaceID     string          `json:"workspace_id"`
	TypeKey         string          `json:"type_key"`
	HierarchyNodeID *string         `json:"hierarchy_node_id"`
	Title           string          `json:"title"`
	Status          string          `json:"status"`
	Attributes      json.RawMessage `json:"attributes"`
}

// CreateEntity creates an entity instance, validating attributes against
// the type schema and checking hierarchy binding constraints.
func (s *Service) CreateEntity(ctx context.Context, in EntityInput) (*dentity.Entity, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := validate.RequiredString("title", in.Title, 300); err != nil {
		return nil, err
	}
	t, err := s.repo.GetType(ctx, idn.TenantID, in.TypeKey)
	if err != nil {
		return nil, err
	}
	if t.IsHierarchyBound && in.HierarchyNodeID == nil {
		return nil, apperrors.Validation("entity type %q is hierarchy-bound; hierarchy_node_id is required", in.TypeKey)
	}
	if err := validateEntityAttributes(t.Attributes, in.Attributes); err != nil {
		return nil, err
	}
	if in.Status != "" && len(t.LifecycleStatuses) > 0 {
		found := false
		for _, st := range t.LifecycleStatuses {
			if st == in.Status {
				found = true
			}
		}
		if !found {
			return nil, apperrors.Validation("status %q is not a lifecycle status of type %q", in.Status, in.TypeKey)
		}
	}
	now := clock.Now()
	e := &dentity.Entity{
		ID:              id.NewID(),
		TenantID:        idn.TenantID,
		WorkspaceID:     in.WorkspaceID,
		TypeKey:         in.TypeKey,
		HierarchyNodeID: in.HierarchyNodeID,
		Title:           in.Title,
		Status:          in.Status,
		Attributes:      in.Attributes,
		CreatedBy:       idn.ID,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := s.repo.CreateEntity(ctx, e); err != nil {
		return nil, err
	}
	return e, nil
}

// validateEntityAttributes mirrors the task engine attribute validation.
func validateEntityAttributes(schema []dentity.AttributeDefinition, attributes json.RawMessage) error {
	attrs := map[string]any{}
	if len(attributes) > 0 {
		if err := json.Unmarshal(attributes, &attrs); err != nil {
			return apperrors.Validation("attributes must be a JSON object")
		}
	}
	allowed := map[string]dentity.AttributeDefinition{}
	for _, a := range schema {
		allowed[a.Key] = a
		if a.Required {
			v, ok := attrs[a.Key]
			if !ok || v == nil || v == "" {
				return apperrors.Validation("attributes.%s is required", a.Key)
			}
		}
	}
	for k, v := range attrs {
		a, ok := allowed[k]
		if !ok {
			return apperrors.Validation("attributes.%s is not defined in the type schema", k)
		}
		if err := checkType(a, v); err != nil {
			return err
		}
	}
	return nil
}

func checkType(a dentity.AttributeDefinition, v any) error {
	ok := false
	switch a.Type {
	case dentity.TypeText, dentity.TypeLongText, dentity.TypeRichText, dentity.TypeURL,
		dentity.TypeEmail, dentity.TypePhone, dentity.TypeDuration:
		_, ok = v.(string)
	case dentity.TypeInteger, dentity.TypeDecimal, dentity.TypeCurrency, dentity.TypeRating:
		_, ok = v.(float64)
	case dentity.TypeBoolean:
		_, ok = v.(bool)
	case dentity.TypeDate, dentity.TypeDateTime:
		s, isStr := v.(string)
		ok = isStr && len(s) >= 8
	case dentity.TypeSingleSel:
		s, isStr := v.(string)
		if !isStr {
			return apperrors.Validation("attributes.%s must be a string", a.Key)
		}
		for _, opt := range a.Options {
			if opt.Value == s {
				return nil
			}
		}
		return apperrors.Validation("attributes.%s value %q is not one of the allowed options", a.Key, s)
	case dentity.TypeMultiSel, dentity.TypeUserRef, dentity.TypeAgentRef, dentity.TypeEntityRef:
		_, ok = v.([]any)
	case dentity.TypeFile, dentity.TypeJSON, dentity.TypeFormula:
		ok = true
	}
	if !ok {
		return apperrors.Validation("attributes.%s does not match declared type %s", a.Key, string(a.Type))
	}
	return nil
}

func (s *Service) Get(ctx context.Context, tenantID, entityID string) (*dentity.Entity, error) {
	return s.repo.GetEntity(ctx, tenantID, entityID)
}

func (s *Service) Update(ctx context.Context, tenantID, entityID string, in EntityInput) (*dentity.Entity, error) {
	e, err := s.repo.GetEntity(ctx, tenantID, entityID)
	if err != nil {
		return nil, err
	}
	t, err := s.repo.GetType(ctx, tenantID, e.TypeKey)
	if err != nil {
		return nil, err
	}
	if in.Title != "" {
		e.Title = in.Title
	}
	if in.Attributes != nil {
		if err := validateEntityAttributes(t.Attributes, in.Attributes); err != nil {
			return nil, err
		}
		e.Attributes = in.Attributes
	}
	if in.Status != "" {
		e.Status = in.Status
	}
	e.UpdatedAt = clock.Now()
	if err := s.repo.UpdateEntity(ctx, e); err != nil {
		return nil, err
	}
	return e, nil
}

func (s *Service) List(ctx context.Context, tenantID string, f Filter, page pagination.PageRequest) (pagination.Page[dentity.Entity], error) {
	items, total, err := s.repo.ListEntities(ctx, tenantID, f, page.Normalize())
	if err != nil {
		return pagination.Page[dentity.Entity]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

func (s *Service) Archive(ctx context.Context, tenantID, entityID string) error {
	return s.repo.ArchiveEntity(ctx, tenantID, entityID, clock.Now())
}

func (s *Service) Restore(ctx context.Context, tenantID, entityID string) error {
	return s.repo.RestoreEntity(ctx, tenantID, entityID)
}

// RelationshipInput creates a typed relationship between entities.
type RelationshipInput struct {
	DefKey   string          `json:"def_key"`
	SourceID string          `json:"source_id"`
	TargetID string          `json:"target_id"`
	Metadata json.RawMessage `json:"metadata"`
}

func (s *Service) CreateRelationship(ctx context.Context, in RelationshipInput) (*dentity.RelationshipInstance, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if in.SourceID == in.TargetID {
		return nil, apperrors.Validation("an entity cannot relate to itself")
	}
	r := &dentity.RelationshipInstance{
		ID:        id.NewID(),
		TenantID:  idn.TenantID,
		DefKey:    in.DefKey,
		SourceID:  in.SourceID,
		TargetID:  in.TargetID,
		Metadata:  in.Metadata,
		CreatedBy: idn.ID,
		CreatedAt: clock.Now(),
	}
	if err := s.repo.CreateRelationship(ctx, r); err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Service) ListRelationships(ctx context.Context, tenantID, entityID string) ([]dentity.RelationshipInstance, error) {
	return s.repo.ListRelationships(ctx, tenantID, entityID)
}

func (s *Service) DeleteRelationship(ctx context.Context, tenantID, relID string) error {
	return s.repo.DeleteRelationship(ctx, tenantID, relID)
}
