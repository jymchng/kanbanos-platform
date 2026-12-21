// Package notification implements the notification engine (PRD 23).
package notification

import "time"

// Channel enumerates delivery channels.
type Channel string

const (
	ChannelInApp     Channel = "in_app"
	ChannelEmail     Channel = "email"
	ChannelWebhook   Channel = "webhook"
	ChannelWebSocket Channel = "websocket"
)

// Notification is one delivery to one recipient.
type Notification struct {
	ID           string     `json:"id"`
	TenantID     string     `json:"tenant_id"`
	RecipientID  string     `json:"recipient_id"`
	Channel      Channel    `json:"channel"`
	Type         string     `json:"type"`
	Title        string     `json:"title"`
	Body         string     `json:"body,omitempty"`
	ResourceType string     `json:"resource_type,omitempty"`
	ResourceID   string     `json:"resource_id,omitempty"`
	Read         bool       `json:"read"`
	ReadAt       *time.Time `json:"read_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

// EventType vocabulary for notification triggers (PRD 23).
const (
	EventAssigned          = "task.assigned"
	EventMentioned         = "comment.mentioned"
	EventCommentCreated    = "comment.created"
	EventTransitioned      = "task.transitioned"
	EventApprovalReq       = "approval.requested"
	EventDueApproaching    = "task.due_date_approaching"
	EventDueExceeded       = "task.due_date_exceeded"
	EventEscalated         = "task.escalated"
	EventAgentFailed       = "agent.execution_failed"
	EventDependencyChanged = "task.dependency_changed"
)

// Rule configures a recipient's notification preferences.
type Rule struct {
	ID         string    `json:"id"`
	TenantID   string    `json:"tenant_id"`
	OwnerID    string    `json:"owner_id"`
	EventTypes []string  `json:"event_types"`
	Channels   []Channel `json:"channels"`
	Enabled    bool      `json:"enabled"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// WebhookEndpoint is an outgoing webhook subscription.
type WebhookEndpoint struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	URL       string    `json:"url"`
	Secret    string    `json:"-"`
	Events    []string  `json:"events"`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
