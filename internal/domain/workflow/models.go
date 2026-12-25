// Package workflow implements the configurable workflow engine (PRD 12).
// No fixed task status enum exists (anti-pattern 34.2): states and
// transitions are configuration, validated by the backend.
package workflow

import (
	"encoding/json"
	"time"
)

// StateCategory groups states for presentation (e.g. column coloring).
type StateCategory string

const (
	CategoryOpen      StateCategory = "open"
	CategoryActive    StateCategory = "active"
	CategoryDone      StateCategory = "done"
	CategoryCancelled StateCategory = "cancelled"
)

type State struct {
	Key         string        `json:"key"`
	Label       string        `json:"label"`
	Description string        `json:"description,omitempty"`
	Color       string        `json:"color,omitempty"`
	Category    StateCategory `json:"category"`
	IsInitial   bool          `json:"is_initial"`
	IsTerminal  bool          `json:"is_terminal"`
	SortOrder   int           `json:"sort_order"`
}

// GuardType enumerates declarative guard kinds. Guards must never evaluate
// arbitrary code (PRD 12.3, anti-pattern 34.8): each kind is interpreted by
// the workflow engine with typed configuration.
type GuardType string

const (
	GuardFieldExists     GuardType = "field_exists"
	GuardFieldNotEquals  GuardType = "field_not_equals"
	GuardFieldEquals     GuardType = "field_equals"
	GuardFieldNotEmpty   GuardType = "field_not_empty"
	GuardTagPresent      GuardType = "tag_present"
	GuardApprovalCount   GuardType = "approval_count_met"
	GuardSubtasksDone    GuardType = "subtasks_in_state"
	GuardActorIsAssignee GuardType = "actor_is_assignee"
	GuardAgentArtifact   GuardType = "agent_artifact_present"
)

type Guard struct {
	Type   GuardType       `json:"type"`
	Field  string          `json:"field,omitempty"`
	Config json.RawMessage `json:"config,omitempty"`
}

type Transition struct {
	Key         string `json:"key"`
	FromKey     string `json:"from"`
	ToKey       string `json:"to"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	// Who may execute the transition: every permission in RequiredPermissions,
	// and Rules (see EvaluateRules).
	RequiredPermissions []string         `json:"required_permissions,omitempty"`
	Rules               []TransitionRule `json:"rules,omitempty"`
	RequiredFields      []string         `json:"required_fields,omitempty"`
	// Resolution metadata a terminal transition asks for (card #175).
	RequireResolution  bool            `json:"require_resolution,omitempty"`
	RequireDuplicateOf bool            `json:"require_duplicate_of,omitempty"`
	Guards             []Guard         `json:"guards,omitempty"`
	AssignOnEnter      AssignmentSpec  `json:"assign_on_enter,omitempty"`
	NotifyOnEnter      []string        `json:"notify_on_enter,omitempty"`
	AutomaticActions   json.RawMessage `json:"automatic_actions,omitempty"`
	AuditNote          string          `json:"audit_note,omitempty"`
}

// AssignmentSpec describes automatic assignment performed when a task
// enters a state (PRD 12.4).
type AssignmentSpec struct {
	UserIDs  []string `json:"user_ids,omitempty"`
	AgentIDs []string `json:"agent_ids,omitempty"`
	TeamKeys []string `json:"team_keys,omitempty"`
}

// DefinitionDocument is the configuration document stored in the
// configuration engine under domain "workflow".
type DefinitionDocument struct {
	Name         string       `json:"name"`
	Description  string       `json:"description,omitempty"`
	InitialState string       `json:"initial_state"`
	States       []State      `json:"states"`
	Transitions  []Transition `json:"transitions"`
}

// Definition is the runtime view of a published workflow definition.
type Definition struct {
	ID       string             `json:"id"` // configuration definition ID
	TenantID string             `json:"tenant_id"`
	Key      string             `json:"key"`
	Version  int                `json:"version"`
	Document DefinitionDocument `json:"document"`
}

// Instance is the lifecycle state of operational work (PRD 2.2). It is an
// operational record, never confused with a Definition.
type Instance struct {
	ID              string    `json:"id"`
	TenantID        string    `json:"tenant_id"`
	WorkflowKey     string    `json:"workflow_key"`
	WorkflowVersion int       `json:"workflow_version"`
	TaskID          string    `json:"task_id"`
	CurrentState    string    `json:"current_state"`
	EnteredAt       time.Time `json:"entered_at"`
}

// History records one executed transition; immutable.
type History struct {
	ID              string    `json:"id"`
	TenantID        string    `json:"tenant_id"`
	TaskID          string    `json:"task_id"`
	WorkflowKey     string    `json:"workflow_key"`
	WorkflowVersion int       `json:"workflow_version"`
	FromState       string    `json:"from_state"`
	ToState         string    `json:"to_state"`
	TransitionKey   string    `json:"transition_key,omitempty"`
	ActorType       string    `json:"actor_type"`
	ActorID         string    `json:"actor_id"`
	Note            string    `json:"note,omitempty"`
	At              time.Time `json:"at"`
}

// GuardContext carries the data guards evaluate against.
type GuardContext struct {
	TaskAttributes  map[string]any
	Tags            []string
	ApprovalsDone   int
	ApprovalsNeeded int
	SubtaskStates   map[string]int // state key -> count
	ActorID         string
	ActorIsAssignee bool
	Artifacts       []string
}

// EvaluateGuard interprets one declarative guard against the context.
// Returns (passed, human-readable failure reason).
func EvaluateGuard(g Guard, gc GuardContext) (bool, string) {
	switch g.Type {
	case GuardFieldExists:
		_, ok := gc.TaskAttributes[g.Field]
		if !ok {
			return false, "required field " + g.Field + " is missing"
		}
		return true, ""
	case GuardFieldNotEmpty:
		v, ok := gc.TaskAttributes[g.Field]
		if !ok || v == nil || v == "" {
			return false, "field " + g.Field + " must not be empty"
		}
		return true, ""
	case GuardFieldEquals:
		var want any
		_ = json.Unmarshal(g.Config, &want)
		got, ok := gc.TaskAttributes[g.Field]
		if !ok || fmtAny(got) != fmtAny(want) {
			return false, "field " + g.Field + " must equal " + fmtAny(want)
		}
		return true, ""
	case GuardFieldNotEquals:
		var want any
		_ = json.Unmarshal(g.Config, &want)
		if got, ok := gc.TaskAttributes[g.Field]; ok && fmtAny(got) == fmtAny(want) {
			return false, "field " + g.Field + " must not equal " + fmtAny(want)
		}
		return true, ""
	case GuardTagPresent:
		var tag string
		_ = json.Unmarshal(g.Config, &tag)
		for _, t := range gc.Tags {
			if t == tag {
				return true, ""
			}
		}
		return false, "missing required tag " + tag
	case GuardApprovalCount:
		var needed int
		_ = json.Unmarshal(g.Config, &needed)
		if needed > 0 && gc.ApprovalsDone < needed {
			return false, "approvals: " + itoa(gc.ApprovalsDone) + "/" + itoa(needed)
		}
		return true, ""
	case GuardSubtasksDone:
		var st string
		_ = json.Unmarshal(g.Config, &st)
		if len(gc.SubtaskStates) == 0 {
			return true, ""
		}
		total, done := 0, 0
		for k, n := range gc.SubtaskStates {
			total += n
			if k == st {
				done += n
			}
		}
		if done < total {
			return false, itoa(total-done) + " subtasks not in state " + st
		}
		return true, ""
	case GuardActorIsAssignee:
		if !gc.ActorIsAssignee {
			return false, "actor must be an assignee"
		}
		return true, ""
	case GuardAgentArtifact:
		var field string
		_ = json.Unmarshal(g.Config, &field)
		if field != "" {
			if v, ok := gc.TaskAttributes[field]; ok && v != nil && v != "" {
				return true, ""
			}
			return false, "agent artifact field " + field + " is required"
		}
		if len(gc.Artifacts) == 0 {
			return false, "at least one artifact is required"
		}
		return true, ""
	default:
		return false, "unknown guard type " + string(g.Type)
	}
}

// SelectTransition finds the transition from state that key names, by key or
// label; an empty key picks the first. It returns nil when there is none.
func SelectTransition(def *Definition, state, key string) *Transition {
	for i := range def.Document.Transitions {
		t := &def.Document.Transitions[i]
		if t.FromKey == state && (t.Key == key || t.Label == key || key == "") {
			return t
		}
	}
	return nil
}

// RequiresApproval reports whether leaving stateKey needs an approval: at
// least one outgoing transition declares the given approval permission or an
// approval-count guard. It is configuration-driven, so the inbox can flag a
// task as awaiting review without hardcoding any state key.
func RequiresApproval(def *Definition, stateKey, approvalPermission string) bool {
	if def == nil {
		return false
	}
	for _, tr := range def.Document.Transitions {
		if tr.FromKey != stateKey {
			continue
		}
		for _, p := range tr.RequiredPermissions {
			if p == approvalPermission {
				return true
			}
		}
		for _, g := range tr.Guards {
			if g.Type == GuardApprovalCount {
				return true
			}
		}
	}
	return false
}

func fmtAny(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case float64:
		return trimFloat(t)
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

func trimFloat(f float64) string {
	if f == float64(int64(f)) {
		return itoa(int(int64(f)))
	}
	b, _ := json.Marshal(f)
	return string(b)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
