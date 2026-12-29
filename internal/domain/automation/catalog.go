package automation

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kanbanos/platform/internal/shared/id"
)

// This file is the one list of what automations can do. The API publishes it,
// saving a rule checks against it, and the executor reads its required config.
// Add a type here together with the code that fires or performs it.

// ConfigField is one setting of an action: a string, or a list of strings.
type ConfigField struct {
	Key         string `json:"key"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
	List        bool   `json:"list,omitempty"`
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
	// NotWith lists the triggers that the action must not be used with.
	NotWith []TriggerType `json:"not_with,omitempty"`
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
			{TriggerWIPLimitExceeded, "A card puts a column over its WIP limit", true},
			{TriggerScheduled, "A time comes: daily, weekly, monthly or by a cron expression", false},
			{TriggerAgentExecStarted, "An agent execution starts", false},
			{TriggerAgentExecCompleted, "An agent execution completes", false},
			{TriggerAgentExecFailed, "An agent execution fails", false},
		},
		Actions: []SupportedAction{
			{Type: ActionChangeState, Description: "Move the card", NeedsCard: true, Config: []ConfigField{
				{Key: "transition_key", Description: "workflow transition to apply", Required: true},
				{Key: "note", Description: "note for the card's history"}}},
			{Type: ActionAssignUser, Description: "Add a person or an agent to the card's assignees", NeedsCard: true, Config: []ConfigField{
				{Key: "identity_id", Description: "ID of the person or agent, or \"reporter\" for the card's reporter", Required: true}}},
			{Type: ActionAddTag, Description: "Add a tag to the card", NeedsCard: true, Config: []ConfigField{
				{Key: "tag_key", Description: "key of the tag", Required: true}}},
			{Type: ActionRemoveTag, Description: "Remove a tag from the card", NeedsCard: true, Config: []ConfigField{
				{Key: "tag_key", Description: "key of the tag", Required: true}}},
			{Type: ActionCreateComment, Description: "Comment on the card", NeedsCard: true, Config: []ConfigField{
				{Key: "body", Description: "text of the comment", Required: true}}},
			{Type: ActionSendNotification, Description: "Notify a person", Config: []ConfigField{
				{Key: "identity_id", Description: "ID of the person, or \"reporter\" for the card's reporter; whoever caused the event if empty"}}},
			// A card that a stale rule creates goes stale as well and would start
			// the rule again, without end.
			{Type: ActionCreateTask, Description: "Create a card", Config: createTaskFields, NotWith: []TriggerType{TriggerTaskStale}},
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
		if a.Type == ActionCreateTask {
			if _, err := a.CreateTaskConfig(); err != nil {
				return fmt.Sprintf("%s action %s", a.Type, err)
			}
			return ""
		}
		for _, field := range supported.Config {
			if field.Required && strings.TrimSpace(a.ConfigString(field.Key)) == "" {
				return fmt.Sprintf("%s action requires %s (%s)", a.Type, field.Key, field.Description)
			}
			if value := a.ConfigString(field.Key); field.Key == "identity_id" && value != "" && !id.IsValid(value) &&
				value != Reporter {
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
	if d.Trigger.Type == TriggerWIPLimitExceeded {
		if _, err := d.Trigger.WIPConfig(); err != nil {
			problems = append(problems, "trigger wip_limit_exceeded: "+err.Error())
		}
	}
	if d.Trigger.Type == TriggerScheduled {
		if _, err := ParseSchedule(d.Trigger.Config, time.Now()); err != nil {
			problems = append(problems, "trigger scheduled: "+err.Error())
		}
		if len(d.Conditions) > 0 {
			problems = append(problems, "conditions are about a card or an event, so trigger scheduled cannot have any")
		}
	}
	if len(d.Actions) == 0 {
		problems = append(problems, "at least one action is required")
	}
	needsCard, notWith := map[ActionType]bool{}, map[ActionType][]TriggerType{}
	for _, supported := range catalog.Actions {
		needsCard[supported.Type], notWith[supported.Type] = supported.NeedsCard, supported.NotWith
	}
	for i, action := range d.Actions {
		if d.Trigger.Type == TriggerScheduled && action.Type == ActionSendNotification && action.ConfigString("identity_id") == "" {
			problems = append(problems, fmt.Sprintf("actions[%d]: %s action requires identity_id with trigger scheduled, which nobody causes", i, action.Type))
			continue
		}
		if problem := action.Problem(); problem != "" {
			problems = append(problems, fmt.Sprintf("actions[%d]: %s", i, problem))
		} else if trigger != nil && !trigger.AboutCard && (needsCard[action.Type] || action.ConfigString("identity_id") == Reporter) {
			problems = append(problems, fmt.Sprintf("actions[%d]: %s action needs a card, but trigger %s is not about one",
				i, action.Type, trigger.Type))
		} else if slices.Contains(notWith[action.Type], d.Trigger.Type) {
			problems = append(problems, fmt.Sprintf("actions[%d]: %s action cannot be used with trigger %s: the new card would start the rule again",
				i, action.Type, d.Trigger.Type))
		}
	}
	return append(problems, d.Unmet...)
}

// MarshalJSON adds the rule's problems, so every reader sees why it cannot run.
func (d Definition) MarshalJSON() ([]byte, error) {
	type plain Definition
	return json.Marshal(struct {
		plain
		Problems []string `json:"problems"`
	}{plain(d), d.Problems()})
}
