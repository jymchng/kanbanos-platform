// Package audit implements the immutable activity and configuration history
// (PRD 24). Every event identifies its actor: human, agent, service account,
// or system automation. Audit records are not editable through normal APIs.
package audit

import (
	"encoding/json"
	"time"
)

// ActorType enumerates actor kinds.
type ActorType string

const (
	ActorHuman   ActorType = "human"
	ActorAgent   ActorType = "agent"
	ActorService ActorType = "service_account"
	ActorSystem  ActorType = "system"
)

// Event is one audit record.
type Event struct {
	ID            string          `json:"id"`
	TenantID      string          `json:"tenant_id"`
	WorkspaceID   *string         `json:"workspace_id,omitempty"`
	ActorType     ActorType       `json:"actor_type"`
	ActorID       string          `json:"actor_id"`
	Action        string          `json:"action"`
	ResourceType  string          `json:"resource_type"`
	ResourceID    string          `json:"resource_id"`
	Before        json.RawMessage `json:"before,omitempty"`
	After         json.RawMessage `json:"after,omitempty"`
	CorrelationID string          `json:"correlation_id,omitempty"`
	Source        string          `json:"source,omitempty"` // rest | mcp | websocket | worker
	IP            string          `json:"ip,omitempty"`
	At            time.Time       `json:"at"`
}

// Common audit actions.
const (
	ActionCreate           = "create"
	ActionUpdate           = "update"
	ActionArchive          = "archive"
	ActionRestore          = "restore"
	ActionCancel           = "cancel"
	ActionReopen           = "reopen"
	ActionDelete           = "delete"
	ActionTransition       = "transition"
	ActionAssign           = "assign"
	ActionClaim            = "claim"
	ActionPublish          = "publish"
	ActionPermissionChange = "permission_change"
	ActionAuthEvent        = "auth_event"
	ActionAuthzDecision    = "authorization_decision"
	ActionMCPToolCall      = "mcp_tool_invocation"
	ActionMCPResourceRead  = "mcp_resource_access"
	ActionAutomationRun    = "automation_execution"
	ActionDelegation       = "delegation"
)
