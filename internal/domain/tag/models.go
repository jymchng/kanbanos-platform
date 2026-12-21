// Package tag implements the flexible classification engine (PRD 14).
// Tags are independent of hierarchy and workflow, support categories and
// nesting, and are queryable across boards subject to authorization.
package tag

import "time"

// Category is a configurable tag namespace (PRD 14.2).
type Category struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id"`
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// Tag is a classifiable label with optional parent (PRD 14.3).
type Tag struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id"`
	WorkspaceID *string   `json:"workspace_id,omitempty"`
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Color       string    `json:"color,omitempty"`
	Icon        string    `json:"icon,omitempty"`
	CategoryKey string    `json:"category_key,omitempty"`
	ParentKey   *string   `json:"parent_key,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// TargetType enumerates taggable resource kinds.
type TargetType string

const (
	TargetTask          TargetType = "task"
	TargetEntity        TargetType = "entity"
	TargetHierarchyNode TargetType = "hierarchy_node"
)

// Binding attaches a tag to a target.
type Binding struct {
	ID         string     `json:"id"`
	TenantID   string     `json:"tenant_id"`
	TagKey     string     `json:"tag_key"`
	TargetType TargetType `json:"target_type"`
	TargetID   string     `json:"target_id"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
}
