package task

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// templateRepository is the optional card-template half of the repository.
type templateRepository interface {
	CreateTemplate(ctx context.Context, template *dtask.CardTemplate) error
	GetTemplate(ctx context.Context, tenantID, templateID string) (*dtask.CardTemplate, error)
	// ListTemplates leaves out templates for boards outside the scope.
	ListTemplates(ctx context.Context, tenantID, workspaceID string, scope dpolicy.ReadScope) ([]dtask.CardTemplate, error)
	UpdateTemplate(ctx context.Context, template *dtask.CardTemplate) error
	DeleteTemplate(ctx context.Context, tenantID, templateID string) error
}

// placementReader is the optional part of the repository that knows which
// workspace a board or node is in.
type placementReader interface {
	BoardWorkspace(ctx context.Context, tenantID, boardID string) (string, error)
	NodeWorkspace(ctx context.Context, tenantID, nodeID string) (string, error)
}

// validatePlacement rejects a node or board that is not in the tenant or lies
// in another workspace. nil and "" mean not placed. Repositories without
// placement support keep the previous behavior. A place that the caller may neither
// read nor put cards on answers like one that does not exist.
func (s *Service) validatePlacement(ctx context.Context, tenantID, workspaceID string, nodeID, boardID *string) error {
	reader, ok := s.repo.(placementReader)
	if !ok {
		return nil
	}
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return err
	}
	for _, place := range []struct {
		field, kind string
		id          *string
		workspace   func(ctx context.Context, tenantID, id string) (string, error)
		readable    func(workspaceID, id string) bool
	}{
		{"board_id", "a board", boardID, reader.BoardWorkspace, scope.Board},
		{"node_id", "a node", nodeID, reader.NodeWorkspace, scope.Node},
	} {
		if place.id == nil || *place.id == "" {
			continue
		}
		found, err := place.workspace(ctx, tenantID, *place.id)
		if err != nil || !place.readable(found, *place.id) && !s.mayPlace(ctx, tenantID, found, place.kind, place.id) {
			return apperrors.Validation("%s does not reference %s in this tenant", place.field, place.kind)
		}
		if found != workspaceID {
			return apperrors.Validation("%s belongs to another workspace", place.field)
		}
	}
	return nil
}

// mayPlace reports whether the caller may create cards on a board or node: a
// role for that need not include view.
func (s *Service) mayPlace(ctx context.Context, tenantID, workspaceID, kind string, placeID *string) bool {
	res := dpolicy.Resource{Type: "task", TenantID: tenantID, Attributes: map[string]any{"workspace_id": workspaceID}, AnyMembership: true}
	if kind == "a board" {
		return s.requireDestination(ctx, res, nil, placeID) == nil
	}
	return s.requireDestination(ctx, res, placeID, nil) == nil
}

func (s *Service) templateRepo() (templateRepository, error) {
	repo, ok := s.repo.(templateRepository)
	if !ok {
		return nil, apperrors.Internal("card templates are not configured")
	}
	return repo, nil
}

// template loads a template that the caller names. One for a board that the
// caller may not read is not found, exactly like one that does not exist.
func (s *Service) template(ctx context.Context, repo templateRepository, tenantID, templateID string) (*dtask.CardTemplate, error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	t, err := repo.GetTemplate(ctx, tenantID, templateID)
	if err != nil {
		return nil, err
	}
	if named(t.BoardID) && !scope.Board(t.WorkspaceID, *t.BoardID) {
		return nil, apperrors.NotFound("card template not found")
	}
	return t, nil
}

func (s *Service) requireTemplate(ctx context.Context, action, tenantID, workspaceID string) error {
	return s.require(ctx, action, dpolicy.Resource{
		Type: "task", TenantID: tenantID,
		Attributes:    map[string]any{"workspace_id": workspaceID},
		AnyMembership: true,
	})
}

// applyCardTemplate merges the template into a create request: type, priority,
// attributes, labels, assignees and a seeded checklist in the description.
func (s *Service) applyCardTemplate(ctx context.Context, tenantID string, in *CreateInput) error {
	repo, err := s.templateRepo()
	if err != nil {
		return err
	}
	tmpl, err := s.template(ctx, repo, tenantID, in.TemplateID)
	if err != nil {
		return err
	}
	if !tmpl.Active {
		return apperrors.Conflict("card template %q is inactive", tmpl.Name)
	}
	if in.WorkspaceID == "" {
		in.WorkspaceID = tmpl.WorkspaceID
	} else if in.WorkspaceID != tmpl.WorkspaceID {
		return apperrors.Validation("the template belongs to another workspace")
	}
	if in.TypeKey == "" {
		in.TypeKey = tmpl.TypeKey
	}
	if in.Priority == "" {
		in.Priority = tmpl.Priority
	}
	if in.BoardID == nil {
		in.BoardID = tmpl.BoardID
	}
	in.Tags = appendUnique(in.Tags, tmpl.DefaultLabels...)
	in.AssigneeIDs = appendUnique(in.AssigneeIDs, tmpl.DefaultAssigneeIDs...)

	merged := map[string]any{}
	if len(tmpl.Attributes) > 0 {
		_ = json.Unmarshal(tmpl.Attributes, &merged)
	}
	if len(in.Attributes) > 0 {
		var supplied map[string]any
		if err := json.Unmarshal(in.Attributes, &supplied); err != nil {
			return apperrors.Validation("attributes must be a JSON object")
		}
		for key, value := range supplied {
			merged[key] = value
		}
	}
	if len(merged) > 0 {
		raw, _ := json.Marshal(merged)
		in.Attributes = raw
	}

	description := strings.TrimSpace(in.Description)
	if description == "" {
		description = tmpl.Description
	}
	if len(tmpl.Checklist) > 0 {
		var b strings.Builder
		b.WriteString(description)
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString("### Checklist\n")
		for _, item := range tmpl.Checklist {
			b.WriteString("- [ ] ")
			b.WriteString(item)
			b.WriteByte('\n')
		}
		in.Description = strings.TrimRight(b.String(), "\n")
	} else {
		in.Description = description
	}

	for _, field := range tmpl.RequiredFields {
		value, ok := merged[field]
		if !ok || value == nil || value == "" {
			return apperrors.Validation("template requires attribute %q", field)
		}
	}
	return nil
}

func appendUnique(base []string, extra ...string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(base)+len(extra))
	for _, value := range append(base, extra...) {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func (s *Service) validateCardTemplate(ctx context.Context, tenantID string, in *dtask.CardTemplateInput) error {
	if err := validate.RequiredString("workspace_id", in.WorkspaceID, 64); err != nil {
		return err
	}
	if utf8.RuneCountInString(strings.TrimSpace(in.Name)) < 2 || utf8.RuneCountInString(in.Name) > 120 {
		return apperrors.Validation("template name must be 2-120 characters")
	}
	if in.TypeKey == "" {
		return apperrors.Validation("type_key is required")
	}
	tt, err := s.types.Get(ctx, tenantID, in.TypeKey)
	if err != nil {
		return err
	}
	if !tt.Active {
		return apperrors.ConfigurationInvalid("task type %q is not active", in.TypeKey)
	}
	if !in.Priority.Valid() {
		return apperrors.Validation("invalid priority %q", string(in.Priority))
	}
	schema := map[string]bool{}
	for _, attr := range tt.AttributeSchema {
		schema[attr.Key] = true
	}
	for _, field := range in.RequiredFields {
		if !schema[field] {
			return apperrors.Validation("required field %q is not in the %q attribute schema", field, in.TypeKey)
		}
	}
	if len(in.Checklist) > 50 {
		return apperrors.Validation("at most 50 checklist items")
	}
	for _, item := range in.Checklist {
		if strings.TrimSpace(item) == "" || utf8.RuneCountInString(item) > 200 {
			return apperrors.Validation("checklist items must be 1-200 characters")
		}
	}
	if len(in.DefaultLabels) > 50 || len(in.DefaultAssigneeIDs) > 50 {
		return apperrors.Validation("at most 50 default labels/assignees")
	}
	if len(in.Attributes) > 0 {
		if err := validateAttributes(tt.AttributeSchema, in.Attributes); err != nil {
			return err
		}
	}
	return s.validatePlacement(ctx, tenantID, in.WorkspaceID, nil, in.BoardID)
}

func (s *Service) CreateCardTemplate(ctx context.Context, tenantID string, in dtask.CardTemplateInput) (*dtask.CardTemplate, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := s.requireTemplate(ctx, dpolicy.ActionConfigure, tenantID, in.WorkspaceID); err != nil {
		return nil, err
	}
	if err := s.validateCardTemplate(ctx, tenantID, &in); err != nil {
		return nil, err
	}
	repo, err := s.templateRepo()
	if err != nil {
		return nil, err
	}
	now := clock.Now()
	active := true
	if in.Active != nil {
		active = *in.Active
	}
	t := &dtask.CardTemplate{
		ID: id.NewID(), TenantID: tenantID, WorkspaceID: in.WorkspaceID, BoardID: in.BoardID,
		Name: strings.TrimSpace(in.Name), Description: in.Description, TypeKey: in.TypeKey,
		Priority: in.Priority, RequiredFields: in.RequiredFields, Checklist: in.Checklist,
		DefaultLabels: appendUnique(nil, in.DefaultLabels...), DefaultAssigneeIDs: appendUnique(nil, in.DefaultAssigneeIDs...),
		Attributes: in.Attributes, Active: active, CreatedBy: idn.ID, CreatedAt: now, UpdatedAt: now,
	}
	if err := repo.CreateTemplate(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Service) ListCardTemplates(ctx context.Context, tenantID, workspaceID string) ([]dtask.CardTemplate, error) {
	if err := s.requireTemplate(ctx, dpolicy.ActionView, tenantID, workspaceID); err != nil {
		return nil, err
	}
	repo, err := s.templateRepo()
	if err != nil {
		return nil, err
	}
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return repo.ListTemplates(ctx, tenantID, workspaceID, scope)
}

func (s *Service) GetCardTemplate(ctx context.Context, tenantID, templateID string) (*dtask.CardTemplate, error) {
	repo, err := s.templateRepo()
	if err != nil {
		return nil, err
	}
	t, err := s.template(ctx, repo, tenantID, templateID)
	if err != nil {
		return nil, err
	}
	if err := s.requireTemplate(ctx, dpolicy.ActionView, tenantID, t.WorkspaceID); err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Service) UpdateCardTemplate(ctx context.Context, tenantID, templateID string, in dtask.CardTemplateInput) (*dtask.CardTemplate, error) {
	repo, err := s.templateRepo()
	if err != nil {
		return nil, err
	}
	t, err := s.template(ctx, repo, tenantID, templateID)
	if err != nil {
		return nil, err
	}
	if err := s.requireTemplate(ctx, dpolicy.ActionConfigure, tenantID, t.WorkspaceID); err != nil {
		return nil, err
	}
	in.WorkspaceID = t.WorkspaceID // it cannot change, and the board must be in it
	if err := s.validateCardTemplate(ctx, tenantID, &in); err != nil {
		return nil, err
	}
	t.Name = strings.TrimSpace(in.Name)
	t.Description = in.Description
	t.TypeKey = in.TypeKey
	t.Priority = in.Priority
	t.BoardID = in.BoardID
	t.RequiredFields = in.RequiredFields
	t.Checklist = in.Checklist
	t.DefaultLabels = appendUnique(nil, in.DefaultLabels...)
	t.DefaultAssigneeIDs = appendUnique(nil, in.DefaultAssigneeIDs...)
	t.Attributes = in.Attributes
	if in.Active != nil {
		t.Active = *in.Active
	}
	t.UpdatedAt = clock.Now()
	if err := repo.UpdateTemplate(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Service) DeleteCardTemplate(ctx context.Context, tenantID, templateID string) error {
	repo, err := s.templateRepo()
	if err != nil {
		return err
	}
	t, err := s.template(ctx, repo, tenantID, templateID)
	if err != nil {
		return err
	}
	if err := s.requireTemplate(ctx, dpolicy.ActionConfigure, tenantID, t.WorkspaceID); err != nil {
		return err
	}
	return repo.DeleteTemplate(ctx, tenantID, templateID)
}
