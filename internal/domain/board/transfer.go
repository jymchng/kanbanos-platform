package board

import (
	"encoding/json"
	"time"
)

// TransferFormat identifies a portable board configuration document. It is a
// configuration interchange format, not a database backup: ids, tenant and
// owner fields, timestamps and secrets are deliberately absent.
const TransferFormat = "kanbanos.board/v1"

// TransferDocument is one board definition plus the exporting user's saved
// views (filter presets) for it.
type TransferDocument struct {
	Format     string            `json:"format"`
	ExportedAt time.Time         `json:"exported_at"`
	Board      BoardExport       `json:"board"`
	SavedViews []SavedViewExport `json:"saved_views"`
}

// BoardExport is the portable half of a BoardDefinition. Key is kept so an
// import can detect a conflict; IDs and ownership are assigned by the target.
type BoardExport struct {
	Key          string          `json:"key"`
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	Icon         string          `json:"icon,omitempty"`
	Color        string          `json:"color,omitempty"`
	TypeKey      string          `json:"type_key,omitempty"`
	WorkflowKey  string          `json:"workflow_key"`
	TaskTypes    []string        `json:"task_types,omitempty"`
	OwnerNodeID  *string         `json:"owner_node_id,omitempty"`
	Columns      []Column        `json:"columns"`
	Swimlanes    SwimlaneConfig  `json:"swimlanes"`
	Filters      json.RawMessage `json:"filters,omitempty"`
	WIP          WIPConfig       `json:"wip"`
	DefaultView  ViewType        `json:"default_view"`
	AllowedViews []ViewType      `json:"allowed_views"`
	CardFields   []string        `json:"card_fields,omitempty"`
}

// SavedViewExport is a portable saved view. Owner, id and timestamps are not
// part of the document; the importing user becomes the owner.
type SavedViewExport struct {
	Name       string          `json:"name"`
	ViewType   ViewType        `json:"view_type"`
	Config     json.RawMessage `json:"config,omitempty"`
	Sharing    string          `json:"sharing"`
	SharedWith []string        `json:"shared_with,omitempty"`
}

// Conflict strategies for an import.
const (
	ConflictRename  = "rename"
	ConflictReplace = "replace"
	ConflictSkip    = "skip"
)

// Import action kinds and outcomes reported by a dry run or a real import.
const (
	TransferItemBoard = "board"
	TransferItemView  = "saved_view"

	TransferActionCreate  = "create"
	TransferActionReplace = "replace"
	TransferActionRename  = "rename"
	TransferActionSkip    = "skip"
)

// TransferAction is one planned or applied change.
type TransferAction struct {
	Item     string `json:"item"`   // board | saved_view
	Name     string `json:"name"`   // source name
	Target   string `json:"target"` // final name/key, empty for skip
	Action   string `json:"action"` // create | replace | rename | skip
	Conflict bool   `json:"conflict"`
	Reason   string `json:"reason,omitempty"`
}

// TransferResult is the dry-run diff or the applied import summary.
type TransferResult struct {
	DryRun   bool             `json:"dry_run"`
	BoardID  string           `json:"board_id,omitempty"`
	Actions  []TransferAction `json:"actions"`
	Created  int              `json:"created"`
	Replaced int              `json:"replaced"`
	Renamed  int              `json:"renamed"`
	Skipped  int              `json:"skipped"`
}
