// Package policy implements the hybrid authorization engine (PRD 17):
// RBAC roles, ABAC rules, resource-based policies, and hierarchical
// permission inheritance, with explainable decisions.
package policy

import (
	"encoding/json"
	"time"
)

// Action is the permission vocabulary (PRD 17.2). Extensible: new actions
// may be registered by configuration without code changes to the evaluator.
const (
	ActionView             = "view"
	ActionCreate           = "create"
	ActionEdit             = "edit"
	ActionDelete           = "delete"
	ActionArchive          = "archive"
	ActionRestore          = "restore"
	ActionAssign           = "assign"
	ActionMove             = "move"
	ActionComment          = "comment"
	ActionAttach           = "attach"
	ActionTransition       = "transition"
	ActionConfigure        = "configure"
	ActionManagePerms      = "manage_permissions"
	ActionExecuteAutomaton = "execute_automation"
	ActionDelegate         = "delegate"
	ActionApprove          = "approve"
	ActionExecute          = "execute"
	ActionClaim            = "claim"
)

// Actions lists the built-in vocabulary.
var Actions = []string{
	ActionView, ActionCreate, ActionEdit, ActionDelete, ActionArchive, ActionRestore,
	ActionAssign, ActionMove, ActionComment, ActionAttach, ActionTransition, ActionConfigure,
	ActionManagePerms, ActionExecuteAutomaton, ActionDelegate, ActionApprove, ActionExecute, ActionClaim,
}

// BuiltinRoleKeys are seeded system roles; tenants may define custom roles.
const (
	RoleTenantAdmin      = "tenant_admin"
	RoleWorkspaceAdmin   = "workspace_admin"
	RoleMember           = "member"
	RoleViewer           = "viewer"
	RoleAgentWorker      = "agent_worker"
	RoleAgentCoordinator = "agent_coordinator"
)

// Role is a named permission collection (PRD 17.3).
type Role struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id"`
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Permissions []string  `json:"permissions"`
	ScopeType   string    `json:"scope_type,omitempty"`
	ScopeID     *string   `json:"scope_id,omitempty"`
	IsSystem    bool      `json:"is_system"`
	CreatedAt   time.Time `json:"created_at"`
}

// ConditionType enumerates declarative ABAC condition kinds.
type ConditionType string

const (
	CondAttributeEquals ConditionType = "attribute_equals"
	CondIsAssignee      ConditionType = "is_assignee"
	CondIsCreator       ConditionType = "is_creator"
	CondSameNode        ConditionType = "same_hierarchy_node"
	CondInNodeSubtree   ConditionType = "in_node_subtree"
	CondIdentityTypeIs  ConditionType = "identity_type_is"
	CondHasCapability   ConditionType = "has_capability"
)

// Rule is a declarative ABAC rule (PRD 17.1).
type Rule struct {
	ID             string          `json:"id"`
	TenantID       string          `json:"tenant_id"`
	Key            string          `json:"key"`
	Description    string          `json:"description,omitempty"`
	Effect         string          `json:"effect"` // allow | deny
	Actions        []string        `json:"actions"`
	ResourceType   string          `json:"resource_type,omitempty"`
	Condition      ConditionType   `json:"condition"`
	ConditionField string          `json:"condition_field,omitempty"`
	ConditionValue json.RawMessage `json:"condition_value,omitempty"`
	Priority       int             `json:"priority"`
	Enabled        bool            `json:"enabled"`
	CreatedAt      time.Time       `json:"created_at"`
}

// Subject is the authorization subject resolved from an authenticated identity.
type Subject struct {
	ID           string   `json:"id"`
	Type         string   `json:"type"` // human | agent | service
	TenantID     string   `json:"tenant_id"`
	RoleKeys     []string `json:"role_keys"`
	Capabilities []string `json:"capabilities,omitempty"`
	Memberships  []string `json:"memberships,omitempty"` // resource IDs (nodes, boards)
	NodeIDs      []string `json:"node_ids,omitempty"`    // hierarchy nodes the subject belongs to
}

// Resource describes the target of an authorization decision.
//
// A resource with neither NodeID nor BoardID is tenant-level: only
// tenant-scoped memberships count for it. Set AnyMembership when the resource
// is not tenant administration but its node or board is unknown or absent
// (board definitions, unplaced tasks, the caller's own subscriptions).
type Resource struct {
	Type       string         `json:"type"` // task | board | hierarchy_node | configuration | ...
	ID         string         `json:"id"`
	TenantID   string         `json:"tenant_id"`
	NodeID     *string        `json:"node_id,omitempty"` // owning hierarchy node
	BoardID    *string        `json:"board_id,omitempty"`
	Attributes map[string]any `json:"attributes,omitempty"` // assignee_ids, creator_id, ...
	// AnyMembership lets a membership narrower than the tenant reach a resource
	// that names no node and no board. Roles count from memberships in the same
	// workspace (Attributes["workspace_id"]); a board or task given by ID is
	// located first. It has no effect when NodeID or BoardID is set.
	AnyMembership bool `json:"-"`
}

// Decision is an explainable authorization result (PRD 17.4).
type Decision struct {
	Allowed      bool     `json:"allowed"`
	Reason       string   `json:"reason"`
	MatchedRules []string `json:"matched_rules,omitempty"`
	// Err is set when access was denied only because the policy data could not
	// be read; asking again later may give another answer.
	Err error `json:"-"`
}

// PermissionInheritance modes for hierarchy nodes (PRD 17.4).
type InheritanceMode string

const (
	Inherit  InheritanceMode = "inherit"
	Extend   InheritanceMode = "extend"
	Restrict InheritanceMode = "restrict"
	Override InheritanceMode = "override"
)
