package board

import (
	"encoding/json"
	"fmt"
	"time"
)

// TransferFormat identifies a portable board configuration document. It is a
// configuration interchange format, not a database backup: ids, tenant and
// owner fields, timestamps and secrets are deliberately absent.
//
// Version 1 documents used "kanbanos.board/v1" and had no format_version;
// they are still accepted and upgraded. Version 2 adds the explicit numeric
// version so a reader can warn instead of guessing.
const (
	TransferFormat         = "kanbanos.board"
	LegacyTransferFormat   = "kanbanos.board/v1"
	CurrentTransferVersion = 2
	MinimumTransferVersion = 1
)

// TransferDocument is one board definition plus the exporting user's saved
// views (filter presets) for it.
type TransferDocument struct {
	Format        string            `json:"format"`
	FormatVersion int               `json:"format_version,omitempty"`
	ExportedAt    time.Time         `json:"exported_at"`
	Board         BoardExport       `json:"board"`
	SavedViews    []SavedViewExport `json:"saved_views"`
}

// TransferVersionInfo is the compatibility verdict for one document. Older
// documents are importable and upgraded; newer ones are previewable with a
// warning but rejected for import until the server supports them.
type TransferVersionInfo struct {
	Format         string   `json:"format"`
	FormatVersion  int      `json:"format_version"` // declared, 0 when absent
	Version        int      `json:"version"`        // effective version
	CurrentVersion int      `json:"current_version"`
	Status         string   `json:"status"` // current | older | newer | incompatible
	Compatible     bool     `json:"compatible"`
	Upgraded       bool     `json:"upgraded,omitempty"`
	Warnings       []string `json:"warnings,omitempty"`
}

const (
	TransferVersionCurrent      = "current"
	TransferVersionOlder        = "older"
	TransferVersionNewer        = "newer"
	TransferVersionIncompatible = "incompatible"
)

// CheckTransferVersion classifies a document. A missing numeric version is
// treated as v1 (the legacy format), which keeps old templates importable.
func CheckTransferVersion(document TransferDocument) TransferVersionInfo {
	info := TransferVersionInfo{
		Format: document.Format, FormatVersion: document.FormatVersion, Version: document.FormatVersion,
		CurrentVersion: CurrentTransferVersion, Warnings: []string{},
	}
	if document.Format != TransferFormat && document.Format != LegacyTransferFormat {
		info.Status, info.Compatible = TransferVersionIncompatible, false
		info.Warnings = append(info.Warnings,
			fmt.Sprintf("unsupported board document format %q (want %q)", document.Format, TransferFormat))
		return info
	}
	version := document.FormatVersion
	if version == 0 {
		version = 1
		info.Warnings = append(info.Warnings,
			"this export has no format_version; importing it as v1")
	}
	info.Version = version
	switch {
	case version < MinimumTransferVersion:
		info.Status, info.Compatible = TransferVersionIncompatible, false
		info.Warnings = append(info.Warnings,
			fmt.Sprintf("template format v%d is not supported (minimum v%d)", version, MinimumTransferVersion))
	case version < CurrentTransferVersion:
		info.Status, info.Compatible, info.Upgraded = TransferVersionOlder, true, true
		info.Warnings = append(info.Warnings,
			fmt.Sprintf("template format v%d is older than v%d; it will be upgraded safely on import", version, CurrentTransferVersion))
	case version == CurrentTransferVersion:
		info.Status, info.Compatible = TransferVersionCurrent, true
	default:
		info.Status, info.Compatible = TransferVersionNewer, false
		info.Warnings = append(info.Warnings,
			fmt.Sprintf("template format v%d is newer than the supported v%d; upgrade KanbanOS before importing", version, CurrentTransferVersion))
	}
	return info
}

// UpgradeTransferDocument stamps an older document with the current format
// and version. Validation still checks its content before anything is written.
func UpgradeTransferDocument(document TransferDocument) TransferDocument {
	document.Format = TransferFormat
	document.FormatVersion = CurrentTransferVersion
	return document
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
	DryRun   bool                `json:"dry_run"`
	BoardID  string              `json:"board_id,omitempty"`
	Version  TransferVersionInfo `json:"version"`
	Actions  []TransferAction    `json:"actions"`
	Created  int                 `json:"created"`
	Replaced int                 `json:"replaced"`
	Renamed  int                 `json:"renamed"`
	Skipped  int                 `json:"skipped"`
}
