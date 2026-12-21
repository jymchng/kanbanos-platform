package entity

import (
	"encoding/json"

	dconfig "github.com/kanbanos/platform/internal/domain/configuration"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// ValidateTypeDocument validates an "entity_type" configuration document:
// stable key, name, attribute schema, and formula expressions with no
// unknown references or dependency cycles.
func ValidateTypeDocument(document json.RawMessage) []dconfig.Issue {
	var in EntityTypeInput
	if err := json.Unmarshal(document, &in); err != nil {
		return []dconfig.Issue{{Path: "$", Code: "invalid_json", Message: err.Error()}}
	}
	var issues []dconfig.Issue
	if err := validate.StableKey("$.key", in.Key); err != nil {
		issues = append(issues, dconfig.Issue{Path: "$.key", Code: "invalid_key", Message: err.Error()})
	}
	if err := validate.RequiredString("$.name", in.Name, 120); err != nil {
		issues = append(issues, dconfig.Issue{Path: "$.name", Code: "required", Message: err.Error()})
	}
	if _, err := validateAttributesSchema(in.Attributes); err != nil {
		issues = append(issues, dconfig.Issue{Path: "$.attributes", Code: "invalid_attributes", Message: err.Error()})
	}
	return issues
}
