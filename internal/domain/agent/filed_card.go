package agent

import "time"

// FiledKind classifies why an agent filed a card for outstanding work.
type FiledKind string

const (
	FiledFollowUp      FiledKind = "follow_up"
	FiledBlocker       FiledKind = "blocker"
	FiledCleanup       FiledKind = "cleanup"
	FiledInvestigation FiledKind = "investigation"
)

// Valid reports whether the kind is one of the allowed follow-up kinds.
func (k FiledKind) Valid() bool {
	switch k {
	case FiledFollowUp, FiledBlocker, FiledCleanup, FiledInvestigation:
		return true
	}
	return false
}

// FiledCard is the provenance record for a card an agent filed. The card is an
// ordinary task; this record says who filed it, why, and where it came from.
type FiledCard struct {
	ID            string    `json:"id"`
	TenantID      string    `json:"tenant_id"`
	AgentID       string    `json:"agent_id"`
	TaskID        string    `json:"task_id"`
	OriginTaskID  *string   `json:"origin_task_id,omitempty"`
	BoardID       *string   `json:"board_id,omitempty"`
	Kind          FiledKind `json:"kind"`
	BlockedReason string    `json:"blocked_reason,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}
