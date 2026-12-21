// Package entity implements the configurable entity engine (PRD 10):
// user-defined entity types with custom attribute schemas, validated
// extensible attributes persisted as JSONB, and typed relationships.
package entity

import (
	"encoding/json"
	"time"
)

// AttributeType enumerates supported custom field types (PRD 10.2).
type AttributeType string

const (
	TypeText      AttributeType = "text"
	TypeLongText  AttributeType = "long_text"
	TypeRichText  AttributeType = "rich_text"
	TypeInteger   AttributeType = "integer"
	TypeDecimal   AttributeType = "decimal"
	TypeBoolean   AttributeType = "boolean"
	TypeDate      AttributeType = "date"
	TypeDateTime  AttributeType = "datetime"
	TypeDuration  AttributeType = "duration"
	TypeURL       AttributeType = "url"
	TypeEmail     AttributeType = "email"
	TypePhone     AttributeType = "phone"
	TypeSingleSel AttributeType = "single_select"
	TypeMultiSel  AttributeType = "multi_select"
	TypeUserRef   AttributeType = "user_reference"
	TypeAgentRef  AttributeType = "agent_reference"
	TypeEntityRef AttributeType = "entity_reference"
	TypeFile      AttributeType = "file_attachment"
	TypeJSON      AttributeType = "json"
	TypeFormula   AttributeType = "formula"
	TypeRating    AttributeType = "rating"
	TypeCurrency  AttributeType = "currency"
)

func (t AttributeType) Valid() bool {
	switch t {
	case TypeText, TypeLongText, TypeRichText, TypeInteger, TypeDecimal, TypeBoolean,
		TypeDate, TypeDateTime, TypeDuration, TypeURL, TypeEmail, TypePhone,
		TypeSingleSel, TypeMultiSel, TypeUserRef, TypeAgentRef, TypeEntityRef,
		TypeFile, TypeJSON, TypeFormula, TypeRating, TypeCurrency:
		return true
	}
	return false
}

// SelectOption is one choice for single/multi-select attributes.
type SelectOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Color string `json:"color,omitempty"`
}

// AttributeDefinition describes one custom attribute of an entity type.
type AttributeDefinition struct {
	Key          string          `json:"key"`
	Label        string          `json:"label"`
	Type         AttributeType   `json:"type"`
	Required     bool            `json:"required"`
	DefaultValue json.RawMessage `json:"default_value,omitempty"`
	Validation   ValidationRule  `json:"validation,omitempty"`
	Options      []SelectOption  `json:"options,omitempty"`
	Placeholder  string          `json:"placeholder,omitempty"`
	Description  string          `json:"description,omitempty"`
	Section      string          `json:"section,omitempty"`
	Searchable   bool            `json:"searchable"`
	Filterable   bool            `json:"filterable"`
	Sortable     bool            `json:"sortable"`
	Groupable    bool            `json:"groupable"`
	ReadOnly     bool            `json:"read_only"`
	Sensitivity  string          `json:"sensitivity,omitempty"` // e.g. "public" | "internal" | "pii"
	// Expression is the formula source for TypeFormula attributes. It is
	// interpreted by the safe evaluator in formula.go, never executed.
	Expression string `json:"expression,omitempty"`
	// DependsOn is computed from Expression when a schema is read; it is not
	// user-authored and is overwritten on every read.
	DependsOn []string `json:"depends_on,omitempty"`
}

// ValidationRule is a declarative validation rule set for an attribute.
type ValidationRule struct {
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	MinLength   *int     `json:"min_length,omitempty"`
	MaxLength   *int     `json:"max_length,omitempty"`
	Pattern     string   `json:"pattern,omitempty"`
	RequireURL  bool     `json:"require_url,omitempty"`
	RequireMail bool     `json:"require_email,omitempty"`
}

// EntityTypeDefinition is a user-defined entity type.
type EntityTypeDefinition struct {
	ID                 string                `json:"id"`
	TenantID           string                `json:"tenant_id"`
	WorkspaceID        *string               `json:"workspace_id,omitempty"`
	Key                string                `json:"key"`
	Name               string                `json:"name"`
	Description        string                `json:"description,omitempty"`
	Icon               string                `json:"icon,omitempty"`
	Color              string                `json:"color,omitempty"`
	IsHierarchyBound   bool                  `json:"is_hierarchy_bound"`
	BoundNodeTypes     []string              `json:"bound_node_types,omitempty"`
	Attributes         []AttributeDefinition `json:"attributes"`
	Relationships      []RelationshipDef     `json:"relationships,omitempty"`
	DefaultPermissions []string              `json:"default_permissions,omitempty"`
	LifecycleStatuses  []string              `json:"lifecycle_statuses,omitempty"`
	DisplayConfig      map[string]any        `json:"display_config,omitempty"`
	CreatedAt          time.Time             `json:"created_at"`
	UpdatedAt          time.Time             `json:"updated_at"`
}

// Entity is one instance of an entity type. Extensible attributes live in
// Attributes (JSONB) and are validated against the type's schema; core
// fields stay strongly typed (PRD 2.3).
type Entity struct {
	ID              string          `json:"id"`
	TenantID        string          `json:"tenant_id"`
	WorkspaceID     string          `json:"workspace_id"`
	TypeKey         string          `json:"type_key"`
	HierarchyNodeID *string         `json:"hierarchy_node_id,omitempty"`
	Title           string          `json:"title"`
	Status          string          `json:"status,omitempty"`
	Attributes      json.RawMessage `json:"attributes,omitempty"`
	CreatedBy       string          `json:"created_by"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
	ArchivedAt      *time.Time      `json:"archived_at,omitempty"`
}

// Cardinality for relationship definitions (PRD 10.4).
type Cardinality string

const (
	OneToOne   Cardinality = "one_to_one"
	OneToMany  Cardinality = "one_to_many"
	ManyToMany Cardinality = "many_to_many"
)

// RelationshipDef is a typed relationship between entity types.
type RelationshipDef struct {
	Key         string      `json:"key"`
	Name        string      `json:"name"`
	SourceType  string      `json:"source_type"`
	TargetType  string      `json:"target_type"`
	Cardinality Cardinality `json:"cardinality"`
	Directed    bool        `json:"directed"`
	Required    bool        `json:"required"`
	Description string      `json:"description,omitempty"`
	Permissions []string    `json:"permissions,omitempty"`
}

// RelationshipInstance links two entity instances via a definition.
type RelationshipInstance struct {
	ID        string          `json:"id"`
	TenantID  string          `json:"tenant_id"`
	DefKey    string          `json:"def_key"`
	SourceID  string          `json:"source_id"`
	TargetID  string          `json:"target_id"`
	Metadata  json.RawMessage `json:"metadata,omitempty"`
	CreatedBy string          `json:"created_by"`
	CreatedAt time.Time       `json:"created_at"`
}
