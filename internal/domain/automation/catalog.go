package automation

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kanbanos/platform/internal/shared/id"
)

// This file is the one list of what automations can do. The API publishes it,
// saving a rule checks against it, and the executor reads its required config.
// Add a type here together with the code that fires or performs it.

// ConfigField is one setting of an action. Every setting is a string.
type ConfigField struct {
	Key         string `json:"key"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

// SupportedTrigger is a trigger that fires.
type SupportedTrigger struct {
	Type        TriggerType `json:"type"`
	Description string      `json:"description"`
	// AboutCard says that the trigger's events concern a card.
	AboutCard bool `json:"about_card"`
}

// SupportedAction is an action that the executor performs.
type SupportedAction struct {
	Type        ActionType    `json:"type"`
	Description string        `json:"description"`
	Config      []ConfigField `json:"config"`
	// NeedsCard says that the action only works on a card.
	NeedsCard bool `json:"needs_card"`
}

// Catalog lists the supported triggers and actions.
type Catalog struct {
	Triggers []SupportedTrigger `json:"triggers"`
	Actions  []SupportedAction  `json:"actions"`
}

// SupportedTypes returns a fresh copy of the catalog.
func SupportedTypes() Catalog {
	return Catalog{
		Triggers: []SupportedTrigger{
			{TriggerWorkflowTransition, "A card moves to another state", true},
			{TriggerTaskAssigned, "A card's assignees are set", true},
			{TriggerEntityCreated, "A card is created", true},
			{TriggerEntityUpdated, "A card is edited", true},
			{TriggerEntityArchived, "A card is archived", true},
			{TriggerTaskStale, "A card stays in one state for too long", true},
			{TriggerDueDateApproaching, "A card is due soon", true},
			{TriggerDueDateExceeded, "A card is overdue", true},
			{TriggerAgentExecStarted, "An agent execution starts", false},
			{TriggerAgentExecCompleted, "An agent execution completes", false},
			{TriggerAgentExecFailed, "An agent execution fails", false},
		},
		Actions: []SupportedAction{
			{ActionChangeState, "Move the card", []ConfigField{
				{"transition_key", "workflow transition to apply", true},
				{"note", "note for the card's history", false}}, true},
			{ActionAssignUser, "Add a person to the card's assignees", []ConfigField{
				{"identity_id", "ID of the person", true}}, true},
			{ActionAddTag, "Add a tag to the card", []ConfigField{{"tag_key", "key of the tag", true}}, true},
			{ActionRemoveTag, "Remove a tag from the card", []ConfigField{{"tag_key", "key of the tag", true}}, true},
			{ActionCreateComment, "Comment on the card", []ConfigField{{"body", "text of the comment", true}}, true},
			{ActionSendNotification, "Notify a person", []ConfigField{
				{"identity_id", "ID of the person; whoever caused the event if empty", false}}, false},
		},
	}
}

// ConfigString reads a string setting of the action, or "".
func (a Action) ConfigString(key string) string {
	var config map[string]any
	_ = json.Unmarshal(a.Config, &config)
	value, _ := config[key].(string)
	return value
}

// Problem says why the action can never run, or returns "".
func (a Action) Problem() string {
	catalog := SupportedTypes()
	names := make([]string, len(catalog.Actions))
	for i, supported := range catalog.Actions {
		names[i] = string(supported.Type)
		if supported.Type != a.Type {
			continue
		}
		for _, field := range supported.Config {
			if field.Required && strings.TrimSpace(a.ConfigString(field.Key)) == "" {
				return fmt.Sprintf("%s action requires %s (%s)", a.Type, field.Key, field.Description)
			}
			if value := a.ConfigString(field.Key); field.Key == "identity_id" && value != "" && !id.IsValid(value) {
				return fmt.Sprintf("%s action has identity_id %q, which is not an identity ID", a.Type, value)
			}
		}
		return ""
	}
	return fmt.Sprintf("action type %q is not supported; use one of %s", string(a.Type), strings.Join(names, ", "))
}

// Problems lists why the rule cannot run as configured. It is empty for a
// rule that can.
func (d *Definition) Problems() []string {
	catalog := SupportedTypes()
	problems := []string{}
	var trigger *SupportedTrigger
	names := make([]string, len(catalog.Triggers))
	for i := range catalog.Triggers {
		names[i] = string(catalog.Triggers[i].Type)
		if catalog.Triggers[i].Type == d.Trigger.Type {
			trigger = &catalog.Triggers[i]
		}
	}
	if trigger == nil {
		problems = append(problems, fmt.Sprintf("trigger type %q is not supported; use one of %s",
			string(d.Trigger.Type), strings.Join(names, ", ")))
	}
	if d.Trigger.Type == TriggerTaskStale {
		if _, _, err := d.Trigger.StaleConfig(); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if len(d.Actions) == 0 {
		problems = append(problems, "at least one action is required")
	}
	needsCard := map[ActionType]bool{}
	for _, supported := range catalog.Actions {
		needsCard[supported.Type] = supported.NeedsCard
	}
	for i, action := range d.Actions {
		if problem := action.Problem(); problem != "" {
			problems = append(problems, fmt.Sprintf("actions[%d]: %s", i, problem))
		} else if trigger != nil && !trigger.AboutCard && needsCard[action.Type] {
			problems = append(problems, fmt.Sprintf("actions[%d]: %s action needs a card, but trigger %s is not about one",
				i, action.Type, trigger.Type))
		}
	}
	return problems
}

// MarshalJSON adds the rule's problems, so every reader sees why it cannot run.
func (d Definition) MarshalJSON() ([]byte, error) {
	type plain Definition
	return json.Marshal(struct {
		plain
		Problems []string `json:"problems"`
	}{plain(d), d.Problems()})
}
