package automation

import (
	appid "github.com/kanbanos/platform/internal/shared/id"
)

// RoutingRuleSchema is the published JSON schema for the ordered alert
// routing array. It mirrors dautomation.AlertRoute and the UUID pattern used
// by validateAlertPolicy; the catch-all ordering invariant is exported as
// x-invariant because JSON Schema cannot express it.
func RoutingRuleSchema() map[string]any {
	stringArray := func(description string) map[string]any {
		return map[string]any{
			"type": "array", "items": map[string]any{"type": "string", "minLength": 1},
			"uniqueItems": true, "description": description,
		}
	}
	uuidArray := func(description string) map[string]any {
		return map[string]any{
			"type": "array", "minItems": 1,
			"items":       map[string]any{"type": "string", "pattern": appid.UUIDPattern},
			"uniqueItems": true, "description": description,
		}
	}
	return map[string]any{
		"$schema":     "https://json-schema.org/draft/2020-12/schema",
		"$id":         "https://kanbanos.dev/schemas/alert-routing.json",
		"title":       "KanbanOS alert routing rules",
		"description": "Ordered routing rules for automation alerts. The first enabled matching rule wins.",
		"type":        "array",
		"x-model":     "internal/domain/automation.AlertRoute",
		"x-invariant": "An enabled catch-all rule (no priorities, type_keys, assignee_ids or board_id) must be the last enabled rule.",
		"items": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"recipients"},
			"properties": map[string]any{
				"enabled": map[string]any{
					"type": "boolean", "default": true,
					"description": "Disabled rules are skipped by matching and conflict checks.",
				},
				"priorities": stringArray("Match tasks with any of these priorities (critical, high, medium, low)."),
				"type_keys":  stringArray("Match tasks with any of these task type keys (for example bug or task)."),
				"assignee_ids": map[string]any{
					"type": "array", "items": map[string]any{"type": "string", "pattern": appid.UUIDPattern},
					"uniqueItems": true,
					"description": "Match tasks with any of these assignee identity ids (a card may have several).",
				},
				"board_id": map[string]any{
					"type": "string", "pattern": appid.UUIDPattern,
					"description": "Match only tasks on this board.",
				},
				"recipients": uuidArray("Identities that receive the alert when this rule wins."),
			},
		},
	}
}
