// Package entity implements the configurable entity engine (PRD 10):
// entity types with custom attribute schemas, entity instances with
// validated JSONB attributes, and typed relationships.
package entity

import (
	"context"
	"encoding/json"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dentity "github.com/kanbanos/platform/internal/domain/entity"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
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

	NodeWorkspace(ctx context.Context, tenantID, nodeID string) (string, error)

	CreateRelationship(ctx context.Context, r *dentity.RelationshipInstance) error
	ListRelationships(ctx context.Context, tenantID, entityID string) ([]dentity.RelationshipInstance, error)
	GetRelationship(ctx context.Context, tenantID, relID string) (*dentity.RelationshipInstance, error)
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
	repo     Repository
	enforcer apppolicy.Enforcer
}

func NewService(repo Repository, enforcer apppolicy.Enforcer) *Service {
	return &Service{repo: repo, enforcer: enforcer}
}

// require authorizes action on an entity through the node it is placed on.
func (s *Service) require(ctx context.Context, action string, e *dentity.Entity) error {
	return apppolicy.Require(ctx, s.enforcer, action, dpolicy.Resource{
		Type: "entity", ID: e.ID, TenantID: e.TenantID, NodeID: e.HierarchyNodeID,
		Attributes: map[string]any{
			"creator_id": e.CreatedBy, "type_key": e.TypeKey, "workspace_id": e.WorkspaceID,
		},
		AnyMembership: true, // an entity outside any node belongs to its workspace
	})
}

// requireStored authorizes action on an entity that already exists.
func (s *Service) requireStored(ctx context.Context, action, tenantID, entityID string) error {
	e, err := s.repo.GetEntity(ctx, tenantID, entityID)
	if err != nil {
		return err
	}
	return s.require(ctx, action, e)
}

// requireRelate authorizes linking two entities: edit on the source, which
// owns the relationship, and view on the target.
func (s *Service) requireRelate(ctx context.Context, tenantID, sourceID, targetID string) error {
	if err := s.requireStored(ctx, dpolicy.ActionEdit, tenantID, sourceID); err != nil {
		return err
	}
	return s.requireStored(ctx, dpolicy.ActionView, tenantID, targetID)
}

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
	if err := apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionConfigure, "entity_type", idn.TenantID); err != nil {
		return nil, err
	}
	if err := validate.StableKey("key", in.Key); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	deps, err := validateAttributesSchema(in.Attributes)
	if err != nil {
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
		Attributes:         stripDependencies(in.Attributes),
		DefaultPermissions: in.DefaultPermissions,
		LifecycleStatuses:  in.LifecycleStatuses,
		DisplayConfig:      in.DisplayConfig,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if err := s.repo.UpsertType(ctx, t); err != nil {
		return nil, err
	}
	t.Attributes = withDependencies(in.Attributes, deps)
	return t, nil
}

// validateAttributesSchema checks attribute definitions: unique keys, valid
// types, select options present for select fields, and well-formed formula
// expressions with existing references and no dependency cycles. It returns
// the formula dependency graph.
func validateAttributesSchema(attrs []dentity.AttributeDefinition) (map[string][]string, error) {
	keys := map[string]bool{}
	for i, a := range attrs {
		if err := validate.StableKey("attributes["+itoa(i)+"].key", a.Key); err != nil {
			return nil, err
		}
		if keys[a.Key] {
			return nil, apperrors.Validation("attribute key %q is duplicated", a.Key)
		}
		keys[a.Key] = true
		if !a.Type.Valid() {
			return nil, apperrors.Validation("attribute %q has unsupported type %q", a.Key, string(a.Type))
		}
		if (a.Type == dentity.TypeSingleSel || a.Type == dentity.TypeMultiSel) && len(a.Options) == 0 {
			return nil, apperrors.Validation("attribute %q requires at least one option", a.Key)
		}
	}
	deps, err := dentity.ValidateAttributeFormulas(attrs)
	if err != nil {
		return nil, apperrors.Validation("%v", err)
	}
	return deps, nil
}

// stripDependencies removes the computed depends_on field so user input can
// never be persisted as if it were derived schema metadata.
func stripDependencies(attrs []dentity.AttributeDefinition) []dentity.AttributeDefinition {
	out := make([]dentity.AttributeDefinition, len(attrs))
	copy(out, attrs)
	for i := range out {
		out[i].DependsOn = nil
	}
	return out
}

// withDependencies returns attributes annotated with their computed formula
// dependencies.
func withDependencies(attrs []dentity.AttributeDefinition, deps map[string][]string) []dentity.AttributeDefinition {
	out := make([]dentity.AttributeDefinition, len(attrs))
	copy(out, attrs)
	for i := range out {
		out[i].DependsOn = deps[out[i].Key]
	}
	return out
}

// enrichDependencies best-effort annotates a stored schema on read. Invalid
// legacy schemas are returned unchanged rather than making the type
// unreadable.
func enrichDependencies(attrs []dentity.AttributeDefinition) []dentity.AttributeDefinition {
	deps, err := dentity.ValidateAttributeFormulas(attrs)
	if err != nil {
		return attrs
	}
	return withDependencies(attrs, deps)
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
	t, err := s.repo.GetType(ctx, tenantID, key)
	if err != nil {
		return nil, err
	}
	t.Attributes = enrichDependencies(t.Attributes)
	return t, nil
}

func (s *Service) ListTypes(ctx context.Context, tenantID string, page pagination.PageRequest) (pagination.Page[dentity.EntityTypeDefinition], error) {
	items, total, err := s.repo.ListTypes(ctx, tenantID, page.Normalize())
	if err != nil {
		return pagination.Page[dentity.EntityTypeDefinition]{}, err
	}
	for i := range items {
		items[i].Attributes = enrichDependencies(items[i].Attributes)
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
	if err := s.require(ctx, dpolicy.ActionCreate, &dentity.Entity{
		TenantID: idn.TenantID, WorkspaceID: in.WorkspaceID, TypeKey: in.TypeKey, HierarchyNodeID: in.HierarchyNodeID,
	}); err != nil {
		return nil, err
	}
	if in.HierarchyNodeID != nil && *in.HierarchyNodeID != "" {
		workspaceID, err := s.repo.NodeWorkspace(ctx, idn.TenantID, *in.HierarchyNodeID)
		if err != nil {
			return nil, apperrors.Validation("hierarchy_node_id does not reference a node in this tenant")
		}
		if workspaceID != in.WorkspaceID {
			return nil, apperrors.Validation("hierarchy_node_id belongs to another workspace")
		}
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
	attributes, err := validateEntityAttributes(t.Attributes, in.Attributes)
	if err != nil {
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
		Attributes:      attributes,
		CreatedBy:       idn.ID,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := s.repo.CreateEntity(ctx, e); err != nil {
		return nil, err
	}
	return e, nil
}

// validateEntityAttributes validates attributes against the type schema and
// computes formula attributes. Formula values are derived, so a client value
// for a formula attribute is overwritten instead of trusted, and a required
// formula does not need to be sent by the caller.
func validateEntityAttributes(schema []dentity.AttributeDefinition, attributes json.RawMessage) (json.RawMessage, error) {
	attrs := map[string]any{}
	if len(attributes) > 0 {
		if err := json.Unmarshal(attributes, &attrs); err != nil {
			return nil, apperrors.Validation("attributes must be a JSON object")
		}
	}
	allowed := map[string]dentity.AttributeDefinition{}
	for _, a := range schema {
		allowed[a.Key] = a
		if a.Required && a.Type != dentity.TypeFormula {
			v, ok := attrs[a.Key]
			if !ok || v == nil || v == "" {
				return nil, apperrors.Validation("attributes.%s is required", a.Key).OnField("attributes." + a.Key)
			}
		}
	}
	for k, v := range attrs {
		a, ok := allowed[k]
		if !ok {
			return nil, apperrors.Validation("attributes.%s is not defined in the type schema", k).OnField("attributes." + k)
		}
		if err := checkType(a, v); err != nil {
			return nil, err
		}
	}
	computed, err := dentity.EvaluateFormulas(schema, attrs)
	if err != nil {
		return nil, apperrors.Validation("%v", err)
	}
	out, err := json.Marshal(computed)
	if err != nil {
		return nil, apperrors.Internal("encode attributes: %v", err)
	}
	return out, nil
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
			return apperrors.Validation("attributes.%s must be a string", a.Key).OnField("attributes." + a.Key)
		}
		for _, opt := range a.Options {
			if opt.Value == s {
				return nil
			}
		}
		return apperrors.Validation("attributes.%s value %q is not one of the allowed options", a.Key, s).OnField("attributes." + a.Key)
	case dentity.TypeMultiSel, dentity.TypeUserRef, dentity.TypeAgentRef, dentity.TypeEntityRef:
		_, ok = v.([]any)
	case dentity.TypeFile, dentity.TypeJSON, dentity.TypeFormula:
		ok = true
	}
	if !ok {
		return apperrors.Validation("attributes.%s does not match declared type %s", a.Key, string(a.Type)).OnField("attributes." + a.Key)
	}
	return nil
}

func (s *Service) Get(ctx context.Context, tenantID, entityID string) (*dentity.Entity, error) {
	e, err := s.repo.GetEntity(ctx, tenantID, entityID)
	if err != nil {
		return nil, err
	}
	if err := s.applyFormulas(ctx, tenantID, e, map[string]*dentity.EntityTypeDefinition{}); err != nil {
		return nil, err
	}
	return e, nil
}

func (s *Service) Update(ctx context.Context, tenantID, entityID string, in EntityInput) (*dentity.Entity, error) {
	e, err := s.repo.GetEntity(ctx, tenantID, entityID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionEdit, e); err != nil {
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
		attributes, err := validateEntityAttributes(t.Attributes, in.Attributes)
		if err != nil {
			return nil, err
		}
		e.Attributes = attributes
	}
	if in.Status != "" {
		e.Status = in.Status
	}
	e.UpdatedAt = clock.Now()
	if err := s.repo.UpdateEntity(ctx, e); err != nil {
		return nil, err
	}
	// Recompute derived attributes for the response even when only core
	// fields changed.
	if err := s.applyFormulas(ctx, tenantID, e, map[string]*dentity.EntityTypeDefinition{e.TypeKey: t}); err != nil {
		return nil, err
	}
	return e, nil
}

func (s *Service) List(ctx context.Context, tenantID string, f Filter, page pagination.PageRequest) (pagination.Page[dentity.Entity], error) {
	items, total, err := s.repo.ListEntities(ctx, tenantID, f, page.Normalize())
	if err != nil {
		return pagination.Page[dentity.Entity]{}, err
	}
	cache := map[string]*dentity.EntityTypeDefinition{}
	for i := range items {
		if err := s.applyFormulas(ctx, tenantID, &items[i], cache); err != nil {
			return pagination.Page[dentity.Entity]{}, err
		}
	}
	return pagination.NewPage(items, total, page), nil
}

// applyFormulas recomputes formula attributes on an entity read so stored
// values can never go stale. The type cache avoids one lookup per row when
// listing entities of the same type.
func (s *Service) applyFormulas(ctx context.Context, tenantID string, e *dentity.Entity, cache map[string]*dentity.EntityTypeDefinition) error {
	t, ok := cache[e.TypeKey]
	if !ok {
		var err error
		t, err = s.repo.GetType(ctx, tenantID, e.TypeKey)
		if err != nil {
			return err
		}
		cache[e.TypeKey] = t
	}
	attrs := map[string]any{}
	if len(e.Attributes) > 0 {
		if err := json.Unmarshal(e.Attributes, &attrs); err != nil {
			return apperrors.Validation("entity %s attributes must be a JSON object", e.ID)
		}
	}
	computed, err := dentity.EvaluateFormulas(t.Attributes, attrs)
	if err != nil {
		return apperrors.Validation("entity %s: %v", e.ID, err)
	}
	out, err := json.Marshal(computed)
	if err != nil {
		return apperrors.Internal("encode entity attributes: %v", err)
	}
	e.Attributes = out
	return nil
}

func (s *Service) Archive(ctx context.Context, tenantID, entityID string) error {
	if err := s.requireStored(ctx, dpolicy.ActionArchive, tenantID, entityID); err != nil {
		return err
	}
	return s.repo.ArchiveEntity(ctx, tenantID, entityID, clock.Now())
}

func (s *Service) Restore(ctx context.Context, tenantID, entityID string) error {
	if err := s.requireStored(ctx, dpolicy.ActionRestore, tenantID, entityID); err != nil {
		return err
	}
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
	if err := s.requireRelate(ctx, idn.TenantID, in.SourceID, in.TargetID); err != nil {
		return nil, err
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
	rel, err := s.repo.GetRelationship(ctx, tenantID, relID)
	if err != nil {
		return err
	}
	if err := s.requireStored(ctx, dpolicy.ActionEdit, tenantID, rel.SourceID); err != nil {
		return err
	}
	return s.repo.DeleteRelationship(ctx, tenantID, relID)
}
