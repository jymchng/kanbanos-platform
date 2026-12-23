package task

import "time"

// Milestone groups cards into a release with an optional version and due
// date. The rollup fields are computed when the milestone is read.
type Milestone struct {
	ID          string     `json:"id"`
	TenantID    string     `json:"tenant_id"`
	WorkspaceID string     `json:"workspace_id"`
	Name        string     `json:"name"`
	Version     string     `json:"version,omitempty"`
	Description string     `json:"description,omitempty"`
	DueDate     *time.Time `json:"due_date,omitempty"`
	ClosedAt    *time.Time `json:"closed_at,omitempty"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`

	// Rollup over the cards assigned to the milestone.
	Total   int  `json:"total"`
	Open    int  `json:"open"`
	Closed  int  `json:"closed"`
	Overdue bool `json:"overdue"`
}

// ComputeOverdue marks a milestone whose due date has passed while cards are
// still open and the milestone itself has not been closed.
func (m *Milestone) ComputeOverdue(now time.Time) {
	m.Overdue = m.DueDate != nil && m.ClosedAt == nil && m.Open > 0 && m.DueDate.Before(now)
}

// ReleaseNotes is one milestone with its cards split by terminal state.
type ReleaseNotes struct {
	Milestone Milestone `json:"milestone"`
	Closed    []Task    `json:"closed"`
	Open      []Task    `json:"open"`
}
