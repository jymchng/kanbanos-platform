package task

import (
	"encoding/json"
	"time"
)

// CardTemplate is a reusable issue form: a task type plus required fields,
// checklist items and defaults applied when a card is created from it.
type CardTemplate struct {
	ID                 string          `json:"id"`
	TenantID           string          `json:"tenant_id"`
	WorkspaceID        string          `json:"workspace_id"`
	BoardID            *string         `json:"board_id,omitempty"`
	Name               string          `json:"name"`
	Description        string          `json:"description,omitempty"`
	TypeKey            string          `json:"type_key"`
	Priority           Priority        `json:"priority,omitempty"`
	RequiredFields     []string        `json:"required_fields,omitempty"`
	Checklist          []string        `json:"checklist,omitempty"`
	DefaultLabels      []string        `json:"default_labels,omitempty"`
	DefaultAssigneeIDs []string        `json:"default_assignee_ids,omitempty"`
	Attributes         json.RawMessage `json:"attributes,omitempty"`
	Active             bool            `json:"active"`
	CreatedBy          string          `json:"created_by"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          time.Time       `json:"updated_at"`
}

// CardTemplateInput is the validated create/update payload.
type CardTemplateInput struct {
	WorkspaceID        string          `json:"workspace_id"`
	BoardID            *string         `json:"board_id"`
	Name               string          `json:"name"`
	Description        string          `json:"description"`
	TypeKey            string          `json:"type_key"`
	Priority           Priority        `json:"priority"`
	RequiredFields     []string        `json:"required_fields"`
	Checklist          []string        `json:"checklist"`
	DefaultLabels      []string        `json:"default_labels"`
	DefaultAssigneeIDs []string        `json:"default_assignee_ids"`
	Attributes         json.RawMessage `json:"attributes"`
	Active             *bool           `json:"active"`
}
