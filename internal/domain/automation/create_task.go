package automation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/kanbanos/platform/internal/shared/id"
)

// CreateTaskConfig is the config of a create_task action.
type CreateTaskConfig struct {
	BoardID     string   `json:"board_id,omitempty"`
	TemplateID  string   `json:"template_id,omitempty"`
	TypeKey     string   `json:"type_key,omitempty"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Priority    string   `json:"priority,omitempty"`
	AssigneeIDs []string `json:"assignee_ids,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

var createTaskFields = []ConfigField{
	{Key: "title", Description: "title of the card", Required: true},
	{Key: "board_id", Description: "ID of the board; may be left out if the template names one"},
	{Key: "type_key", Description: "card type; may be left out with a template"},
	{Key: "template_id", Description: "ID of a card template"},
	{Key: "description", Description: "text of the card"},
	{Key: "priority", Description: "critical, high, medium or low"},
	{Key: "assignee_ids", Description: "IDs of people", List: true},
	{Key: "tags", Description: "keys of tags", List: true},
}

// CreateTaskConfig reads the config of a create_task action and checks what can
// be checked without the database.
func (a Action) CreateTaskConfig() (CreateTaskConfig, error) {
	var c CreateTaskConfig
	if len(a.Config) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(a.Config))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&c); err != nil {
			return c, fmt.Errorf("has an invalid config: %s", strings.TrimPrefix(err.Error(), "json: "))
		}
	}
	switch {
	case strings.TrimSpace(c.Title) == "":
		return c, fmt.Errorf("requires title (title of the card)")
	case utf8.RuneCountInString(c.Title) > 300:
		return c, fmt.Errorf("has a title of more than 300 characters")
	case c.BoardID == "" && c.TemplateID == "":
		return c, fmt.Errorf("requires board_id, or a template_id whose template names a board")
	case c.TypeKey == "" && c.TemplateID == "":
		return c, fmt.Errorf("requires type_key or template_id")
	}
	for key, value := range map[string]string{"board_id": c.BoardID, "template_id": c.TemplateID} {
		if value != "" && !id.IsUUID(value) {
			return c, fmt.Errorf("has %s %q, which is not an ID", key, value)
		}
	}
	for _, value := range c.AssigneeIDs {
		if !id.IsUUID(value) {
			return c, fmt.Errorf("has assignee_ids with %q, which is not an identity ID", value)
		}
	}
	return c, nil
}
