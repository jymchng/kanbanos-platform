// Package configuration models the metadata-driven configuration engine
// (PRD 8). Configuration definitions are distinct from operational records
// (PRD 2.2): a definition describes behavior, instances obey it.
package configuration

import (
	"encoding/json"
	"time"

	sharederrors "github.com/kanbanos/platform/internal/shared/errors"
)

// Domain identifies which subsystem a configuration definition drives.
type Domain string

const (
	DomainHierarchySchema Domain = "hierarchy_schema"
	DomainEntityType      Domain = "entity_type"
	DomainBoardType       Domain = "board_type"
	DomainWorkflow        Domain = "workflow"
	DomainTaskType        Domain = "task_type"
	DomainAutomation      Domain = "automation"
	DomainPolicy          Domain = "policy"
	DomainNaming          Domain = "naming"
	DomainTemplate        Domain = "template"
	DomainView            Domain = "view"
)

// DefinitionStatus is the lifecycle of a definition (the pointer to the
// newest version); VersionStatus is the lifecycle of one immutable version.
type DefinitionStatus string

const (
	DefinitionDraft      DefinitionStatus = "draft"
	DefinitionPublished  DefinitionStatus = "published"
	DefinitionDeprecated DefinitionStatus = "deprecated"
	DefinitionArchived   DefinitionStatus = "archived"
)

type VersionStatus string

const (
	VersionDraft      VersionStatus = "draft"
	VersionPublished  VersionStatus = "published"
	VersionDeprecated VersionStatus = "deprecated"
	VersionArchived   VersionStatus = "archived"
)

// ScopeType defines where a configuration applies. Scope chains enable
// inheritance: tenant -> workspace -> hierarchy node -> board.
type ScopeType string

const (
	ScopeTenant    ScopeType = "tenant"
	ScopeWorkspace ScopeType = "workspace"
	ScopeNode      ScopeType = "hierarchy_node"
	ScopeBoard     ScopeType = "board"
)

// Definition is a configuration definition: the identity of a configurable
// subsystem artifact with inheritance parent and current status.
type Definition struct {
	ID            string           `json:"id"`
	TenantID      string           `json:"tenant_id"`
	WorkspaceID   *string          `json:"workspace_id,omitempty"`
	Domain        Domain           `json:"domain"`
	Key           string           `json:"key"`
	Name          string           `json:"name"`
	Description   string           `json:"description,omitempty"`
	ParentID      *string          `json:"parent_id,omitempty"`
	ParentVersion *int             `json:"parent_version,omitempty"`
	ScopeType     ScopeType        `json:"scope_type"`
	ScopeID       *string          `json:"scope_id,omitempty"`
	LatestVersion int              `json:"latest_version"`
	Status        DefinitionStatus `json:"status"`
	CreatedBy     string           `json:"created_by"`
	CreatedAt     time.Time        `json:"created_at"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

// Version is one immutable snapshot of a definition document. Publishing a
// version is irreversible; further changes create new versions (PRD 8.3).
type Version struct {
	ID            string          `json:"id"`
	DefinitionID  string          `json:"definition_id"`
	TenantID      string          `json:"tenant_id"`
	Version       int             `json:"version"`
	Status        VersionStatus   `json:"status"`
	Document      json.RawMessage `json:"document"`
	ChangeSummary string          `json:"change_summary,omitempty"`
	CreatedBy     string          `json:"created_by"`
	CreatedAt     time.Time       `json:"created_at"`
	PublishedBy   string          `json:"published_by,omitempty"`
	PublishedAt   *time.Time      `json:"published_at,omitempty"`
}

// Issue is an actionable validation error with a precise property path.
type Issue = sharederrors.ValidationIssue

// ImportDocument is a portable, versioned JSON configuration document used
// by import/export (PRD 8.6).
type ImportDocument struct {
	Format      string               `json:"format"` // "kanbanos.config/v1"
	TenantKey   string               `json:"tenant_key,omitempty"`
	Definitions []ExportedDefinition `json:"definitions"`
}

type ExportedDefinition struct {
	Domain      Domain            `json:"domain"`
	Key         string            `json:"key"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	ParentKey   string            `json:"parent_key,omitempty"`
	ScopeType   ScopeType         `json:"scope_type"`
	Versions    []ExportedVersion `json:"versions"`
}

type ExportedVersion struct {
	Version       int             `json:"version"`
	Status        VersionStatus   `json:"status"`
	Document      json.RawMessage `json:"document"`
	ChangeSummary string          `json:"change_summary,omitempty"`
}
