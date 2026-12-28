// Package board implements the configurable board engine (PRD 11). Boards
// are visualization/operational contexts; they are NOT coupled to workflows
// (anti-pattern 34.4): columns project workflow states, they are not states.
package board

import (
	"encoding/json"
	"time"
)

// BoardType is a configurable board archetype (PRD 11.2).
type BoardType struct {
	ID                 string         `json:"id"`
	TenantID           string         `json:"tenant_id"`
	Key                string         `json:"key"`
	Name               string         `json:"name"`
	Description        string         `json:"description,omitempty"`
	Icon               string         `json:"icon,omitempty"`
	PresentationConfig map[string]any `json:"presentation_config,omitempty"`
}

// Column is a visual projection of one or more workflow states.
type Column struct {
	Key                string   `json:"key"`
	Label              string   `json:"label"`
	StateKeys          []string `json:"state_keys"`
	Position           int      `json:"position"`
	WIPLimit           *int     `json:"wip_limit,omitempty"`
	Color              string   `json:"color,omitempty"`
	Description        string   `json:"description,omitempty"`
	CollapsedByDefault bool     `json:"collapsed_by_default"`
}

// SwimlaneConfig defines row grouping (PRD 11.5).
type SwimlaneConfig struct {
	Mode      string `json:"mode"` // none | assignee | agent | task_type | tag | parent | custom_field | state
	FieldKey  string `json:"field_key,omitempty"`
	SortOrder string `json:"sort_order,omitempty"`
}

// WIPConfig defines limit behavior when exceeded (PRD 11.7).
type WIPConfig struct {
	BoardLevel *int   `json:"board_level,omitempty"`
	Behavior   string `json:"behavior"` // warn | block | require_justification
	Notify     bool   `json:"notify"`
}

// ViewType enumerates view kinds; Kanban is primary (PRD 15.1).
type ViewType string

// Canonical maps other names of a view type to the stored one: the web app
// saves board views as "board", and an unnamed view is a kanban view.
func (v ViewType) Canonical() ViewType {
	if v == "" || v == "board" {
		return ViewKanban
	}
	return v
}

// Known reports whether v is a supported view type.
func (v ViewType) Known() bool {
	switch v {
	case ViewKanban, ViewTable, ViewList, ViewCalendar:
		return true
	}
	return false
}

const (
	ViewKanban   ViewType = "kanban"
	ViewTable    ViewType = "table"
	ViewList     ViewType = "list"
	ViewCalendar ViewType = "calendar"
)

// BoardDefinition is the full board configuration.
type BoardDefinition struct {
	ID              string          `json:"id"`
	TenantID        string          `json:"tenant_id"`
	WorkspaceID     string          `json:"workspace_id"`
	Key             string          `json:"key"`
	Name            string          `json:"name"`
	Description     string          `json:"description,omitempty"`
	Icon            string          `json:"icon,omitempty"`
	Color           string          `json:"color,omitempty"`
	TypeKey         string          `json:"type_key"`
	WorkflowKey     string          `json:"workflow_key"`
	TaskTypes       []string        `json:"task_types,omitempty"`
	OwnerNodeID     *string         `json:"owner_node_id,omitempty"` // optional linkage to hierarchy
	OwnerIdentityID *string         `json:"owner_identity_id,omitempty"`
	Columns         []Column        `json:"columns"`
	Swimlanes       SwimlaneConfig  `json:"swimlanes"`
	Filters         json.RawMessage `json:"filters,omitempty"`
	WIP             WIPConfig       `json:"wip"`
	DefaultView     ViewType        `json:"default_view"`
	AllowedViews    []ViewType      `json:"allowed_views"`
	CardFields      []string        `json:"card_fields,omitempty"`
	Version         int             `json:"version"` // raised by every update
	CreatedBy       string          `json:"created_by"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
	ArchivedAt      *time.Time      `json:"archived_at,omitempty"`
}

// SavedView is a persisted view configuration with sharing scope (PRD 15.3).
type SavedView struct {
	ID         string          `json:"id"`
	TenantID   string          `json:"tenant_id"`
	BoardID    *string         `json:"board_id,omitempty"`
	OwnerID    string          `json:"owner_id"`
	Name       string          `json:"name"`
	ViewType   ViewType        `json:"view_type"`
	Config     json.RawMessage `json:"config"`
	Sharing    string          `json:"sharing"` // private | users | team | workspace | tenant
	SharedWith []string        `json:"shared_with,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

// BoardSnapshot is the data payload for the kanban UI: columns with cards.
type BoardSnapshot struct {
	Definition BoardDefinition   `json:"definition"`
	Columns    []ColumnWithCards `json:"columns"`
	// Total counts every card on the board, or every card that matches when the
	// snapshot was filtered, including cards left out below.
	Total int `json:"total"`
	// Limit is the most cards this snapshot could hold. Truncated says the
	// board has more: the newest Limit cards are in Columns, while Total and
	// the column counts still cover all of them.
	Limit     int  `json:"limit"`
	Truncated bool `json:"truncated"`
	// HiddenPendingTriage counts the board's cards that still await a triage
	// decision and are therefore in no column. Omitted when there are none.
	HiddenPendingTriage int64 `json:"hidden_pending_triage,omitempty"`
	// Dependencies are the blocks/depends_on edges whose endpoints are both
	// on this board and, when it is truncated, in Columns. The graph view
	// consumes them read-only.
	Dependencies []TaskDependency `json:"dependencies,omitempty"`
	// Links are the remaining named relationships (duplicates, relates_to,
	// clones, caused_by, ...) between the same cards.
	Links []TaskDependency `json:"links,omitempty"`
}

// TaskDependency is one directed dependency edge as stored in
// task_relationships. TypeKey is blocks or depends_on.
type TaskDependency struct {
	FromTaskID string `json:"from_task_id"`
	ToTaskID   string `json:"to_task_id"`
	TypeKey    string `json:"type_key"`
}

type ColumnWithCards struct {
	Column    Column `json:"column"`
	Cards     []Card `json:"cards"`
	CardCount int    `json:"card_count"` // all cards in the column, returned or not
	WIPUsage  int    `json:"wip_usage"`
	WIPLimit  *int   `json:"wip_limit"`
	OverLimit bool   `json:"over_limit"`
}

// Card is the presentation projection of a task on a board.
type Card struct {
	ID          string          `json:"id"`
	Number      int64           `json:"number"`
	Title       string          `json:"title"`
	TypeKey     string          `json:"type_key"`
	StateKey    string          `json:"state_key"`
	Priority    string          `json:"priority,omitempty"`
	AssigneeIDs []string        `json:"assignee_ids,omitempty"`
	AgentID     string          `json:"agent_id,omitempty"`
	Tags        []string        `json:"tags,omitempty"`
	DueDate     *time.Time      `json:"due_date,omitempty"`
	Fields      json.RawMessage `json:"fields,omitempty"` // card fields projection
	Position    float64         `json:"position"`
	Version     int             `json:"version"`
	// StateEnteredAt is when the card entered its current workflow state; the
	// board uses it for aging badges.
	StateEnteredAt *time.Time `json:"state_entered_at,omitempty"`
	// Cancellation metadata lets the board render cancelled cards distinctly.
	CancelledAt  *time.Time `json:"cancelled_at,omitempty"`
	CancelReason string     `json:"cancel_reason,omitempty"`
	// Blocked mirrors the task's dependency state for the card badge.
	Blocked bool `json:"blocked,omitempty"`
	// MilestoneID groups the card into a release (card #165).
	MilestoneID *string `json:"milestone_id,omitempty"`
	// Classification the board filters on (card #166).
	ComponentIDs  []string `json:"component_ids,omitempty"`
	FixVersionIDs []string `json:"fix_version_ids,omitempty"`
}
