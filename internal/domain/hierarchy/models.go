// Package hierarchy implements the fully configurable organizational
// structure engine (PRD 9). Node types and relationship rules are
// database-backed configuration; there are no fixed hierarchy level enums
// (anti-pattern 34.1). Node instances use one generic model with strongly
// typed core fields and validated extensible metadata (PRD 9.4).
package hierarchy

import (
	"encoding/json"
	"time"
)

// NodeType is a user-defined node type inside a hierarchy schema.
type NodeType struct {
	ID                 string          `json:"id"`
	TenantID           string          `json:"tenant_id"`
	SchemaID           string          `json:"schema_id"`
	Key                string          `json:"key"`
	LabelSingular      string          `json:"label_singular"`
	LabelPlural        string          `json:"label_plural"`
	Description        string          `json:"description,omitempty"`
	Icon               string          `json:"icon,omitempty"`
	Color              string          `json:"color,omitempty"`
	IsContainer        bool            `json:"is_container"`
	IsBoard            bool            `json:"is_board"`
	SortOrder          int             `json:"sort_order"`
	Active             bool            `json:"active"`
	MetadataSchema     json.RawMessage `json:"metadata_schema,omitempty"`
	AllowedOperations  []string        `json:"allowed_operations,omitempty"`
	DefaultPermissions []string        `json:"default_permissions,omitempty"`
}

// RelationshipRule constrains parent-child pairs inside a schema.
type RelationshipRule struct {
	ID          string         `json:"id"`
	TenantID    string         `json:"tenant_id"`
	SchemaID    string         `json:"schema_id"`
	ParentKey   string         `json:"parent_key"`
	ChildKey    string         `json:"child_key"`
	MinChildren *int           `json:"min_children,omitempty"`
	MaxChildren *int           `json:"max_children,omitempty"`
	Required    bool           `json:"required"`
	Ordered     bool           `json:"ordered"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

// SchemaDocument is the configuration document stored in the configuration
// engine (domain "hierarchy_schema").
type SchemaDocument struct {
	Name          string             `json:"name"`
	Description   string             `json:"description,omitempty"`
	NodeTypes     []NodeTypeSpec     `json:"node_types"`
	Relationships []RelationshipSpec `json:"relationships"`
}

type NodeTypeSpec struct {
	Key            string          `json:"key"`
	Label          string          `json:"label"`
	LabelPlural    string          `json:"label_plural,omitempty"`
	Description    string          `json:"description,omitempty"`
	Icon           string          `json:"icon,omitempty"`
	Color          string          `json:"color,omitempty"`
	IsContainer    bool            `json:"is_container"`
	IsBoard        bool            `json:"is_board"`
	MetadataSchema json.RawMessage `json:"metadata_schema,omitempty"`
	MaxDepth       *int            `json:"max_depth,omitempty"`
}

type RelationshipSpec struct {
	Parent      string `json:"parent"`
	Child       string `json:"child"`
	MinChildren *int   `json:"min_children,omitempty"`
	MaxChildren *int   `json:"max_children,omitempty"`
	Required    bool   `json:"required"`
	Ordered     bool   `json:"ordered"`
}

// Node is a hierarchy node instance, stored separately from definitions.
type Node struct {
	ID          string          `json:"id"`
	TenantID    string          `json:"tenant_id"`
	WorkspaceID string          `json:"workspace_id"`
	SchemaID    string          `json:"schema_id"`
	NodeTypeKey string          `json:"node_type_key"`
	ParentID    *string         `json:"parent_id,omitempty"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Metadata    json.RawMessage `json:"metadata,omitempty"`
	Path        string          `json:"path"`  // materialized path "/<root-id>/.../<parent-id>/"
	Depth       int             `json:"depth"` // 0 for roots
	Position    int             `json:"position"`
	CreatedBy   string          `json:"created_by"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	ArchivedAt  *time.Time      `json:"archived_at,omitempty"`
	// PathNames holds the names of the nodes above it, root first. Search
	// results only.
	PathNames []string `json:"path_names,omitempty"`
	// Hidden marks an ancestor that the caller may not read: only its id is set.
	Hidden bool `json:"hidden,omitempty"`
}

// NodeRelationship is a cross-hierarchy typed relationship instance (PRD 9.9):
// related_to, depends_on, owned_by, sponsored_by, reports_to, part_of, references.
type NodeRelationship struct {
	ID         string          `json:"id"`
	TenantID   string          `json:"tenant_id"`
	FromNodeID string          `json:"from_node_id"`
	ToNodeID   string          `json:"to_node_id"`
	RelType    string          `json:"rel_type"`
	Metadata   json.RawMessage `json:"metadata,omitempty"`
	CreatedBy  string          `json:"created_by"`
	CreatedAt  time.Time       `json:"created_at"`
	// Hidden says that the id of a node which the caller may not read is left out.
	Hidden bool `json:"hidden,omitempty"`
}

// MoveResult reports the effect of a reparenting operation.
type MoveResult struct {
	MovedNodeIDs int    `json:"moved_node_ids"`
	NewPath      string `json:"new_path"`
	NewDepth     int    `json:"new_depth"`
}

// Storage approach (PRD 9.5): adjacency list (parent_id) + materialized path
// (path, depth). Ancestor/descendant/subtree lookups use the path prefix;
// reparenting rewrites descendant paths in a single transaction; recursive
// CTEs are used for aggregation queries. This balances correctness, index
// support, and query simplicity.
const PathSeparator = "/"
