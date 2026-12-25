// Package tenant models isolated tenant environments and workspaces.
// A tenant is the root isolation boundary; workspaces are independent
// platform concepts and are NOT mandatory hierarchy levels (PRD 7.2).
package tenant

import "time"

type Status string

const (
	StatusActive   Status = "active"
	StatusArchived Status = "archived"
)

type Tenant struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Slug        string       `json:"slug"`
	Description string       `json:"description,omitempty"`
	Status      Status       `json:"status"`
	Config      TenantConfig `json:"config,omitempty"`
	Version     int          `json:"version"` // raised by every update
	CreatedAt   time.Time    `json:"created_at"`
	UpdatedAt   time.Time    `json:"updated_at"`
	ArchivedAt  *time.Time   `json:"archived_at,omitempty"`
}

// TenantConfig carries tenant-level presentation and terminology overrides.
// Internal identifiers and API contracts remain stable; only display labels
// are configurable (PRD 25.3).
type TenantConfig struct {
	Terminology map[string]string `json:"terminology,omitempty"`
	Locale      string            `json:"locale,omitempty"`
	Timezone    string            `json:"timezone,omitempty"`
	Features    map[string]bool   `json:"features,omitempty"`
}

type Workspace struct {
	ID          string     `json:"id"`
	TenantID    string     `json:"tenant_id"`
	Name        string     `json:"name"`
	Slug        string     `json:"slug"`
	Description string     `json:"description,omitempty"`
	Status      Status     `json:"status"`
	Version     int        `json:"version"` // raised by every update
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	ArchivedAt  *time.Time `json:"archived_at,omitempty"`
}
