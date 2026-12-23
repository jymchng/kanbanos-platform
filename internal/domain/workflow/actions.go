package workflow

import (
	"encoding/json"
	"fmt"
	"strings"
)

// PostActionType enumerates the ordered actions a transition can run after
// the state change. Every action runs in the transition's transaction: one
// failure rolls the whole transition back.
type PostActionType string

const (
	PostActionAssign     PostActionType = "assign"
	PostActionSetFields  PostActionType = "set_fields"
	PostActionAddTags    PostActionType = "add_tags"
	PostActionRemoveTags PostActionType = "remove_tags"
	PostActionComment    PostActionType = "comment"
	PostActionNotify     PostActionType = "notify"
	PostActionCreateLink PostActionType = "create_link"
)

// PostTransitionAction is one declarative action. Only the fields relevant to
// Type are read; the JSON shape is shared so a workflow document stays simple.
type PostTransitionAction struct {
	Type        PostActionType `json:"type"`
	AssigneeIDs []string       `json:"assignee_ids,omitempty"`
	// Fields sets task fields: title, description, priority, due_date are
	// top-level fields; every other key is merged into task attributes.
	Fields     map[string]any `json:"fields,omitempty"`
	Tags       []string       `json:"tags,omitempty"`
	Body       string         `json:"body,omitempty"`
	Recipients []string       `json:"recipients,omitempty"`
	Title      string         `json:"title,omitempty"`
	ToTaskID   string         `json:"to_task_id,omitempty"`
	LinkType   string         `json:"link_type,omitempty"`
}

// Validate checks the action's shape. References (identities, tasks, tags)
// are resolved by the task engine when the action runs.
func (a PostTransitionAction) Validate() error {
	switch a.Type {
	case PostActionAssign:
		if len(a.AssigneeIDs) == 0 {
			return fmt.Errorf("assign needs assignee_ids")
		}
	case PostActionSetFields:
		if len(a.Fields) == 0 {
			return fmt.Errorf("set_fields needs fields")
		}
	case PostActionAddTags, PostActionRemoveTags:
		if len(a.Tags) == 0 {
			return fmt.Errorf("%s needs tags", a.Type)
		}
	case PostActionComment:
		if strings.TrimSpace(a.Body) == "" {
			return fmt.Errorf("comment needs a body")
		}
	case PostActionNotify:
		if len(a.Recipients) == 0 {
			return fmt.Errorf("notify needs recipients")
		}
		if strings.TrimSpace(a.Title) == "" {
			return fmt.Errorf("notify needs a title")
		}
	case PostActionCreateLink:
		if strings.TrimSpace(a.ToTaskID) == "" {
			return fmt.Errorf("create_link needs to_task_id")
		}
	default:
		return fmt.Errorf("unknown post-transition action %q", a.Type)
	}
	return nil
}

// ParsePostTransitionActions decodes a transition's automatic_actions array.
// An empty document means no actions; any malformed entry is an error so a
// bad workflow never half-runs.
func ParsePostTransitionActions(raw json.RawMessage) ([]PostTransitionAction, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var actions []PostTransitionAction
	if err := json.Unmarshal(raw, &actions); err != nil {
		return nil, fmt.Errorf("automatic_actions: %w", err)
	}
	for i, action := range actions {
		if err := action.Validate(); err != nil {
			return nil, fmt.Errorf("automatic_actions[%d]: %w", i, err)
		}
	}
	return actions, nil
}
