// Package search holds saved card queries. Query parsing itself lives in
// domain/task because it compiles to a task Filter.
package search

import "time"

// SavedSearch is a named, reusable card query. OwnerID is the identity that
// created it; Shared exposes it to the rest of the tenant for links.
type SavedSearch struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	OwnerID   string    `json:"owner_id"`
	Name      string    `json:"name"`
	Query     string    `json:"query"`
	Shared    bool      `json:"shared"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
