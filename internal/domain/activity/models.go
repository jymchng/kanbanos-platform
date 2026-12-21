// Package activity defines the merged board activity stream: one
// chronological, paginated view over task events, comments, workflow
// transitions and agent presence heartbeats.
package activity

import (
	"encoding/json"
	"time"
)

// Kind identifies which source produced an entry.
type Kind string

const (
	KindTaskEvent  Kind = "task_event"
	KindComment    Kind = "comment"
	KindTransition Kind = "transition"
	KindPresence   Kind = "presence"
)

// Entry is one item in the board activity feed.
type Entry struct {
	ID         string          `json:"id"`
	Kind       Kind            `json:"kind"`
	Action     string          `json:"action"`
	TaskID     string          `json:"task_id,omitempty"`
	TaskTitle  string          `json:"task_title,omitempty"`
	ActorID    string          `json:"actor_id,omitempty"`
	ActorType  string          `json:"actor_type,omitempty"`
	ActorName  string          `json:"actor_name,omitempty"`
	Summary    string          `json:"summary,omitempty"`
	Payload    json.RawMessage `json:"payload,omitempty"`
	OccurredAt time.Time       `json:"occurred_at"`
}
