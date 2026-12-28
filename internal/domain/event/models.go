// Package event defines the structured domain event vocabulary (PRD 21.2).
// Events are persisted (transactional outbox), replayable, and delivered to
// WebSocket subscribers and the automation engine.
package event

import (
	"encoding/json"
	"time"

	"github.com/kanbanos/platform/internal/shared/id"
)

// Well-known event types. Each is published somewhere; docs/architecture/
// event-architecture.md lists the same names (vocabulary_test.go checks both).
const (
	TypeTaskCreated         = "task.created"
	TypeTaskUpdated         = "task.updated"
	TypeTaskAssigned        = "task.assigned"
	TypeTaskClaimed         = "task.claimed"
	TypeTaskReleased        = "task.released"
	TypeTaskCompleted       = "task.completed"
	TypeTaskTransitioned    = "task.transitioned"
	TypeTaskReverted        = "task.reverted"
	TypeTaskArchived        = "task.archived"
	TypeTaskCancelled       = "task.cancelled"
	TypeTaskRestored        = "task.restored"
	TypeTaskReopened        = "task.reopened"
	TypeTaskTriaged         = "task.triaged"
	TypeTaskPostAction      = "task.post_action"
	TypeTaskLinkCreated     = "task.link.created"
	TypeNodeMoved           = "hierarchy.node.moved"
	TypeCommentCreated      = "comment.created"
	TypeApprovalRequested   = "approval.requested"
	TypeCommentResolved     = "comment.resolved"
	TypeCommentUnresolved   = "comment.unresolved"
	TypeAgentPresence       = "agent.presence"
	TypeAttachmentCreated   = "attachment.created"
	TypeAttachmentDeleted   = "attachment.deleted"
	TypeReviewRequested     = "task.review.requested"
	TypeReviewVerdict       = "task.review.verdict"
	TypeHandoffCreated      = "task.handoff.created"
	TypeAgentExecStarted    = "agent.execution.started"
	TypeAgentExecProgress   = "agent.execution.progress"
	TypeAgentExecCompleted  = "agent.execution.completed"
	TypeAgentExecFailed     = "agent.execution.failed"
	TypeNotificationCreated = "notification.created"
)

// Names the due date scan gives to the automation rules it runs. They are
// never published.
const (
	TypeTaskDueApproaching = "task.due_date_approaching"
	TypeTaskDueExceeded    = "task.due_date_exceeded"
)

// Event is the transport-neutral domain event envelope.
type Event struct {
	ID            string          `json:"id"`
	TenantID      string          `json:"tenant_id"`
	WorkspaceID   *string         `json:"workspace_id,omitempty"`
	Type          string          `json:"type"`
	AggregateType string          `json:"aggregate_type"`
	AggregateID   string          `json:"aggregate_id"`
	ActorType     string          `json:"actor_type"`
	ActorID       string          `json:"actor_id"`
	Payload       json.RawMessage `json:"payload,omitempty"`
	OccurredAt    time.Time       `json:"occurred_at"`
	Seq           int64           `json:"seq,omitempty"` // global sequence for replay
	// Late is set when the worker tries a failed step again, so that later
	// events may have been handled already.
	Late bool `json:"-"`
}

// New constructs an event envelope with defaults filled.
func New(tenantID, eventType, aggregateType, aggregateID, actorType, actorID string, payload json.RawMessage) Event {
	return Event{
		ID:            id.NewID(),
		TenantID:      tenantID,
		Type:          eventType,
		AggregateType: aggregateType,
		AggregateID:   aggregateID,
		ActorType:     actorType,
		ActorID:       actorID,
		Payload:       payload,
		OccurredAt:    time.Now().UTC(),
	}
}
