// Package identity models humans, AI agents, and service accounts as
// first-class participants (PRD 2.4, 16). Agents additionally carry an
// AgentProfile (package agent) with capabilities and execution limits.
package identity

import "time"

type IdentityType string

const (
	TypeHuman          IdentityType = "human"
	TypeAgent          IdentityType = "agent"
	TypeServiceAccount IdentityType = "service_account"
)

type Status string

const (
	StatusActive    Status = "active"
	StatusSuspended Status = "suspended"
	StatusRevoked   Status = "revoked"
)

type CredentialType string

const (
	CredentialPassword   CredentialType = "password"
	CredentialAPIKey     CredentialType = "api_key"
	CredentialAgentToken CredentialType = "agent_token"
)

// Identity is the shared identity record for all participant kinds.
type Identity struct {
	ID          string         `json:"id"`
	TenantID    string         `json:"tenant_id"`
	Type        IdentityType   `json:"type"`
	Username    string         `json:"username,omitempty"`
	DisplayName string         `json:"display_name"`
	Email       string         `json:"email,omitempty"`
	AvatarURL   string         `json:"avatar_url,omitempty"`
	Description string         `json:"description,omitempty"`
	Status      Status         `json:"status"`
	Metadata    map[string]any `json:"metadata,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// Credential stores hashed secrets only. Prefix is a non-secret short
// identifier shown to users for rotation/revocation flows.
type Credential struct {
	ID         string         `json:"id"`
	TenantID   string         `json:"tenant_id"`
	IdentityID string         `json:"identity_id"`
	Type       CredentialType `json:"type"`
	Name       string         `json:"name,omitempty"`
	Prefix     string         `json:"prefix"`
	SecretHash string         `json:"-"`
	Status     Status         `json:"status"`
	ExpiresAt  *time.Time     `json:"expires_at,omitempty"`
	LastUsedAt *time.Time     `json:"last_used_at,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
}

// Membership binds an identity to a tenant, workspace, hierarchy node,
// team, project, or board with a set of roles (PRD 16.2).
type Membership struct {
	ID           string    `json:"id"`
	TenantID     string    `json:"tenant_id"`
	WorkspaceID  *string   `json:"workspace_id,omitempty"`
	IdentityID   string    `json:"identity_id"`
	ResourceType string    `json:"resource_type"`
	ResourceID   *string   `json:"resource_id,omitempty"`
	RoleKeys     []string  `json:"role_keys"`
	CreatedAt    time.Time `json:"created_at"`
	// Resource names the scope in membership lists. Nil for a tenant
	// membership and when the resource no longer exists.
	Resource *MembershipResource `json:"resource,omitempty"`
}

// MembershipResource says in words what a membership is on.
type MembershipResource struct {
	Name string `json:"name"`
	// Path holds the names above it, from the workspace down.
	Path     []string `json:"path"`
	Archived bool     `json:"archived"`
}

// Resource type constants for membership scoping.
const (
	ResourceTenant        = "tenant"
	ResourceWorkspace     = "workspace"
	ResourceHierarchyNode = "hierarchy_node"
	ResourceBoard         = "board"
)

// CreateIdentityInput is the validated input for identity creation.
type CreateIdentityInput struct {
	Type        IdentityType
	Username    string
	DisplayName string
	Email       string
	Description string
	Metadata    map[string]any
}

// CreateCredentialInput is the input for credential issuance. The plaintext
// secret is consumed by the service and never persisted.
type CreateCredentialInput struct {
	IdentityID string
	Type       CredentialType
	Name       string
	Secret     string
	TTL        *time.Duration
}
