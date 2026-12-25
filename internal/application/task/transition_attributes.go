package task

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	dentity "github.com/kanbanos/platform/internal/domain/entity"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// mergeAttributes returns the task's attributes with the submitted ones merged
// in, after authorizing and validating what they change:
//
//   - a value equal to the stored one is not a change and is ignored, so a
//     client may send a whole form back;
//   - a field the transition asks for needs no more than the transition itself;
//   - any other field needs the edit permission on the task, as in Update.
//
// Only changed fields are validated, because the others keep their values.
// Nothing is written here, so a refusal leaves the card untouched.
func (g *transitionGate) mergeAttributes(tr *dworkflow.Transition, submitted map[string]any) (json.RawMessage, error) {
	if len(submitted) == 0 {
		return g.task.Attributes, nil
	}
	merged := map[string]any{}
	if len(g.task.Attributes) > 0 {
		_ = json.Unmarshal(g.task.Attributes, &merged)
	}
	// Compare and validate the JSON form, whatever Go types the caller used.
	raw, err := json.Marshal(submitted)
	if err != nil {
		return nil, apperrors.Validation("attributes must be a JSON object")
	}
	changed := map[string]any{}
	_ = json.Unmarshal(raw, &changed)
	needEdit := []string{}
	for key, value := range changed {
		if stored, ok := merged[key]; ok && reflect.DeepEqual(stored, value) {
			delete(changed, key)
			continue
		}
		if !asksFor(tr, key) {
			needEdit = append(needEdit, key)
		}
	}
	if len(changed) == 0 {
		return g.task.Attributes, nil
	}
	if len(needEdit) > 0 {
		if dec := g.permission(dpolicy.ActionEdit); !dec.Allowed {
			slices.Sort(needEdit)
			return nil, apperrors.Forbidden(
				"forbidden: transition %q does not ask for attributes %s, so changing them needs the edit permission: %s",
				tr.Key, strings.Join(needEdit, ", "), dec.Reason,
			).WithDetails(map[string]any{"transition_key": tr.Key, "attributes": needEdit, "reason": dec.Reason})
		}
	}
	if err := g.validateChanged(tr, changed); err != nil {
		return nil, err
	}
	for key, value := range changed {
		merged[key] = value
	}
	return json.Marshal(merged)
}

// asksFor reports whether the workflow itself wants the caller to provide the
// field: it is in required_fields, or a guard of this transition only checks
// that it is present. A guard that checks the value outweighs a presence guard,
// because a caller must not be able to set the value that is being checked.
func asksFor(tr *dworkflow.Transition, field string) bool {
	if slices.Contains(tr.RequiredFields, field) {
		return true
	}
	asked := false
	for _, guard := range tr.Guards {
		if guard.Field != field {
			continue
		}
		switch guard.Type {
		case dworkflow.GuardFieldEquals, dworkflow.GuardFieldNotEquals:
			return false
		case dworkflow.GuardFieldExists, dworkflow.GuardFieldNotEmpty:
			asked = true
		}
	}
	return asked
}

// validateChanged checks changed attributes against the task type. A field the
// transition asks for but the type does not declare has no definition to check
// and is accepted: no other operation could set it.
func (g *transitionGate) validateChanged(tr *dworkflow.Transition, changed map[string]any) error {
	tt, err := g.s.types.Get(g.ctx, g.task.TenantID, g.task.TypeKey)
	if err != nil {
		return err
	}
	var schema []dentity.AttributeDefinition
	declared := map[string]bool{}
	for _, definition := range tt.AttributeSchema {
		if _, ok := changed[definition.Key]; ok {
			schema = append(schema, definition)
			declared[definition.Key] = true
		}
	}
	check := map[string]any{}
	for key, value := range changed {
		if declared[key] || !asksFor(tr, key) {
			check[key] = value
		}
	}
	raw, err := json.Marshal(check)
	if err != nil {
		return apperrors.Validation("attributes must be a JSON object")
	}
	return validateAttributes(schema, raw)
}
