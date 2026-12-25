package task

import (
	"context"
	"encoding/json"

	dentity "github.com/kanbanos/platform/internal/domain/entity"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// callerActionPermission names the permission a transition action needs when
// the caller supplies it: the one its direct equivalent needs. A notification
// has none; it addresses people about the card, like a comment.
var callerActionPermission = map[dworkflow.PostActionType]string{
	dworkflow.PostActionAssign:     dpolicy.ActionAssign,
	dworkflow.PostActionSetFields:  dpolicy.ActionEdit,
	dworkflow.PostActionAddTags:    dpolicy.ActionEdit,
	dworkflow.PostActionRemoveTags: dpolicy.ActionEdit,
	dworkflow.PostActionCreateLink: dpolicy.ActionEdit,
	dworkflow.PostActionComment:    dpolicy.ActionComment,
	dworkflow.PostActionNotify:     dpolicy.ActionComment,
}

// checkCallerActions authorizes and validates the actions a caller attached to
// a transition. It runs before the transaction, so a refusal writes nothing.
// configured holds the workflow's own actions: they were authorized when the
// workflow was published and are read here only for the links they will add.
func (s *Service) checkCallerActions(ctx context.Context, t *dtask.Task, configured, supplied []dworkflow.PostTransitionAction) error {
	for i, action := range supplied {
		permission, ok := callerActionPermission[action.Type]
		if !ok {
			return apperrors.Validation("actions[%d]: unknown action %q", i, action.Type)
		}
		if dec := s.enforcer.Authorize(ctx, permission, "task", taskResource(t)); !dec.Allowed {
			return apperrors.Forbidden("forbidden: actions[%d] (%s): %s", i, action.Type, dec.Reason)
		}
	}
	var links []dtask.TaskRelationship
	for _, action := range configured {
		if action.Type == dworkflow.PostActionCreateLink {
			links = append(links, actionLink(t, action))
		}
	}
	for _, action := range supplied {
		switch action.Type {
		case dworkflow.PostActionSetFields:
			if err := s.checkSetFields(ctx, t, action.Fields); err != nil {
				return err
			}
		case dworkflow.PostActionCreateLink:
			link := actionLink(t, action)
			if err := validateRelationshipType(link.FromTaskID, link.ToTaskID, link.TypeKey); err != nil {
				return err
			}
			if err := s.validateRelationshipTarget(ctx, t.TenantID, link.FromTaskID, link.ToTaskID, link.TypeKey, links...); err != nil {
				return err
			}
			links = append(links, link)
		}
	}
	return nil
}

// checkSetFields applies the title and attribute rules of Update. Only the
// attributes being set are checked, because the others keep their values.
func (s *Service) checkSetFields(ctx context.Context, t *dtask.Task, fields map[string]any) error {
	attributes := map[string]any{}
	for key, value := range fields {
		switch key {
		case "title":
			title, ok := value.(string)
			if !ok {
				return apperrors.Validation("title must be a non-empty string")
			}
			if err := validateTitle(title); err != nil {
				return err
			}
		case "description", "priority", "due_date":
			// Checked when the action runs.
		default:
			attributes[key] = value
		}
	}
	if len(attributes) == 0 {
		return nil
	}
	tt, err := s.types.Get(ctx, t.TenantID, t.TypeKey)
	if err != nil {
		return err
	}
	var schema []dentity.AttributeDefinition
	for _, definition := range tt.AttributeSchema {
		if _, ok := attributes[definition.Key]; ok {
			schema = append(schema, definition)
		}
	}
	raw, err := json.Marshal(attributes)
	if err != nil {
		return apperrors.Validation("attributes must be a JSON object")
	}
	return validateAttributes(schema, raw)
}

// actionLink is the relationship a create_link action adds.
func actionLink(t *dtask.Task, action dworkflow.PostTransitionAction) dtask.TaskRelationship {
	linkType := action.LinkType
	if linkType == "" {
		linkType = dtask.RelRelated
	}
	return dtask.TaskRelationship{FromTaskID: t.ID, ToTaskID: action.ToTaskID, TypeKey: linkType}
}

// validateRelationshipType checks the parts of a new link that need no lookup.
func validateRelationshipType(fromTaskID, toTaskID, typeKey string) error {
	if fromTaskID == toTaskID {
		return apperrors.Validation("a task cannot relate to itself")
	}
	if !knownRelTypes[typeKey] {
		// Custom relationship types must be declared by configuration.
		return apperrors.Validation("unknown relationship type %q; custom types must be registered in configuration", typeKey)
	}
	return nil
}

// validateRelationshipTarget checks that the target is in the tenant and that
// the link closes no cycle. pending holds links about to be stored with it.
func (s *Service) validateRelationshipTarget(ctx context.Context, tenantID, fromTaskID, toTaskID, typeKey string, pending ...dtask.TaskRelationship) error {
	if _, err := s.repo.Get(ctx, tenantID, toTaskID); err != nil {
		return err
	}
	if !dtask.RelationshipRejectsCycle(typeKey) {
		return nil
	}
	cycle, err := s.dependencyWouldCycle(ctx, tenantID, fromTaskID, toTaskID, typeKey, pending...)
	if err != nil {
		return err
	}
	if cycle {
		return apperrors.Validation("dependency would create a cycle")
	}
	return nil
}
