// Package agent implements the AI agent engine (PRD 18). Agents are
// first-class identities with capabilities, authorization scopes, execution
// records, delegation, and concurrency limits. The platform is not coupled
// to any LLM provider (PRD 16.4).
package agent

import (
	"encoding/json"
	"time"
)

// Status of an agent profile.
type Status string

const (
	StatusAvailable Status = "available"
	StatusBusy      Status = "busy"
	StatusDisabled  Status = "disabled"
	StatusOffline   Status = "offline"
)

// Valid reports whether the status is a known agent status.
func (s Status) Valid() bool {
	switch s {
	case StatusAvailable, StatusBusy, StatusDisabled, StatusOffline:
		return true
	}
	return false
}

// Presence is the last-seen heartbeat of an agent identity. ActiveTaskCount
// mirrors the agent profile counter unless the heartbeat overrides it.
type Presence struct {
	AgentID         string          `json:"agent_id"`
	TenantID        string          `json:"tenant_id"`
	AgentName       string          `json:"agent_name,omitempty"`
	Username        string          `json:"username,omitempty"`
	Status          Status          `json:"status"`
	ActiveTaskCount int             `json:"active_task_count"`
	TaskIDs         []string        `json:"task_ids"`
	Metadata        json.RawMessage `json:"metadata,omitempty"`
	LastSeenAt      time.Time       `json:"last_seen_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

// PresenceEvent is one append-only heartbeat record, used by activity feeds.
type PresenceEvent struct {
	ID              string    `json:"id"`
	TenantID        string    `json:"tenant_id"`
	AgentID         string    `json:"agent_id"`
	Status          Status    `json:"status"`
	ActiveTaskCount int       `json:"active_task_count"`
	TaskIDs         []string  `json:"task_ids"`
	BoardIDs        []string  `json:"board_ids"`
	At              time.Time `json:"at"`
}

// Profile carries agent-specific attributes bound to an identity of type
// "agent" (package identity).
type Profile struct {
	ID                      string          `json:"id"` // equals identity ID
	TenantID                string          `json:"tenant_id"`
	Provider                string          `json:"provider,omitempty"`
	Model                   string          `json:"model,omitempty"`
	Runtime                 string          `json:"runtime,omitempty"`
	Capabilities            []string        `json:"capabilities"`
	SupportedTools          []string        `json:"supported_tools,omitempty"`
	Endpoint                string          `json:"endpoint,omitempty"`
	Status                  Status          `json:"status"`
	MaxConcurrentTasks      int             `json:"max_concurrent_tasks"`
	MaxConcurrentExecutions int             `json:"max_concurrent_executions"`
	MaxActiveDelegations    int             `json:"max_active_delegations"`
	ActiveTasks             int             `json:"active_tasks"`
	Metadata                json.RawMessage `json:"metadata,omitempty"`
	CreatedAt               time.Time       `json:"created_at"`
	UpdatedAt               time.Time       `json:"updated_at"`
}

// Capability is a registered, describable capability (PRD 18.4).
type Capability struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ExecutionStatus enumerates execution lifecycle states.
type ExecutionStatus string

const (
	ExecQueued    ExecutionStatus = "queued"
	ExecRunning   ExecutionStatus = "running"
	ExecCompleted ExecutionStatus = "completed"
	ExecFailed    ExecutionStatus = "failed"
	ExecCancelled ExecutionStatus = "cancelled"
)

// Execution is an auditable agent execution record (PRD 18.5). Credentials
// and secrets must never be stored here (security requirement 29.2).
type Execution struct {
	ID         string          `json:"id"`
	TenantID   string          `json:"tenant_id"`
	AgentID    string          `json:"agent_id"`
	TaskID     string          `json:"task_id"`
	ParentID   *string         `json:"parent_id,omitempty"` // delegation parent
	Status     ExecutionStatus `json:"status"`
	InputRefs  []string        `json:"input_refs,omitempty"`
	OutputRefs []string        `json:"output_refs,omitempty"`
	Error      string          `json:"error,omitempty"`
	TokenUsage json.RawMessage `json:"token_usage,omitempty"`
	CostInfo   json.RawMessage `json:"cost_info,omitempty"`
	Logs       []string        `json:"logs,omitempty"`
	StartedAt  *time.Time      `json:"started_at,omitempty"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

// Delegation is an explicit execution relationship between agents (PRD 18.6).
type Delegation struct {
	ID                 string          `json:"id"`
	TenantID           string          `json:"tenant_id"`
	CoordinatorAgentID string          `json:"coordinator_agent_id"`
	DelegateAgentID    string          `json:"delegate_agent_id"`
	TaskID             string          `json:"task_id"`
	ParentExecutionID  string          `json:"parent_execution_id,omitempty"`
	ExecutionID        string          `json:"execution_id,omitempty"`
	Status             ExecutionStatus `json:"status"`
	Note               string          `json:"note,omitempty"`
	CreatedAt          time.Time       `json:"created_at"`
}

// Handoff sources: written by a person/agent, or created automatically when
// an agent delegates a task.
const (
	HandoffSourceManual     = "manual"
	HandoffSourceDelegation = "delegation"
)

// Handoff is a structured baton-pass note on a task (KOS-IMP-05): who hands
// off to whom, what was decided, where the artifacts are, and what is still
// open. It records the task state at handoff time so the receiving role can
// resume without re-reading the whole thread.
type Handoff struct {
	ID             string    `json:"id"`
	TenantID       string    `json:"tenant_id"`
	TaskID         string    `json:"task_id"`
	FromIdentityID string    `json:"from_identity_id,omitempty"`
	FromRole       string    `json:"from_role,omitempty"`
	ToIdentityID   string    `json:"to_identity_id,omitempty"`
	ToRole         string    `json:"to_role,omitempty"`
	Summary        string    `json:"summary"`
	Decisions      []string  `json:"decisions"`
	ArtifactLinks  []string  `json:"artifact_links"`
	OpenQuestions  []string  `json:"open_questions"`
	TaskState      string    `json:"task_state,omitempty"`
	Source         string    `json:"source"` // manual | delegation
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
}

// HandoffInput is the validated input for a manual handoff note. From and
// to identities default to the caller and the receiving role respectively.
type HandoffInput struct {
	FromIdentityID string   `json:"from_identity_id"`
	FromRole       string   `json:"from_role"`
	ToIdentityID   string   `json:"to_identity_id"`
	ToRole         string   `json:"to_role"`
	Summary        string   `json:"summary"`
	Decisions      []string `json:"decisions"`
	ArtifactLinks  []string `json:"artifact_links"`
	OpenQuestions  []string `json:"open_questions"`
}

// DiscoveryQuery is the input for capability-matched work discovery (PRD 18.2).
type DiscoveryQuery struct {
	WorkspaceID     string   `json:"workspace_id,omitempty"`
	NodeID          *string  `json:"node_id,omitempty"`
	BoardID         *string  `json:"board_id,omitempty"`
	Capabilities    []string `json:"capabilities,omitempty"`
	UnassignedOnly  bool     `json:"unassigned_only,omitempty"`
	IncludeAssigned bool     `json:"include_assigned,omitempty"`
	Limit           int      `json:"limit,omitempty"`
}

// ClaimInput performs an atomic, non-conflicting task claim (PRD 18.7).
type ClaimInput struct {
	TaskID          string
	AgentID         string
	ExpectedVersion int // optimistic concurrency on the task row
}
