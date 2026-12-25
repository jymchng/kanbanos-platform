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

// Recipient addresses one identity's inbox.
type Recipient struct {
	TenantID   string
	IdentityID string
}

// EventType vocabulary for notification triggers (PRD 23).
const (
	EventAssigned          = "task.assigned"
	EventMentioned         = "comment.mentioned"
	EventCommentCreated    = "comment.created"
	EventTransitioned      = "task.transitioned"
	EventCancelled         = "task.cancelled"
	EventReopened          = "task.reopened"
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

// WebhookEndpoint is an outgoing webhook subscription. The HMAC secret is
// never serialized: it is returned once when the endpoint is created.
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

// Inbox category filter values. The inbox is the recipient-scoped view of
// notifications; categories group notification types without hardcoding any
// workflow or task semantics.
const (
	InboxAll             = "all"
	InboxUnread          = "unread"
	InboxMentioned       = "mentioned"
	InboxAssigned        = "assigned"
	InboxReviewRequested = "review_requested"
)

// InboxFilter selects a slice of an identity's notifications.
type InboxFilter struct {
	Category   string `json:"category"`
	UnreadOnly bool   `json:"unread_only"`
}

// Valid reports whether the category is one the inbox understands. An empty
// category means "all".
func (c InboxFilter) Valid() bool {
	switch c.Category {
	case "", InboxAll, InboxUnread, InboxMentioned, InboxAssigned, InboxReviewRequested:
		return true
	}
	return false
}

// InboxCounts is the unread/category summary returned to an identity.
type InboxCounts struct {
	Total           int64 `json:"total"`
	Unread          int64 `json:"unread"`
	Mentioned       int64 `json:"mentioned"`
	Assigned        int64 `json:"assigned"`
	ReviewRequested int64 `json:"review_requested"`
}

// Preference is one per-identity delivery switch for a notification type on
// a channel. Absence of a row means the default: deliver.
type Preference struct {
	EventType string    `json:"event_type"`
	Channel   Channel   `json:"channel"`
	Enabled   bool      `json:"enabled"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ValidChannel reports whether c is a channel the preference API accepts.
func ValidChannel(c Channel) bool {
	switch c {
	case ChannelInApp, ChannelEmail, ChannelWebhook, ChannelWebSocket:
		return true
	}
	return false
}

// Mute suppresses notifications for one resource (a task or thread) owned by
// one identity. A nil Until is an indefinite mute; a timestamp is a snooze.
type Mute struct {
	ID           string     `json:"id"`
	TenantID     string     `json:"tenant_id"`
	OwnerID      string     `json:"owner_id"`
	ResourceType string     `json:"resource_type"`
	ResourceID   string     `json:"resource_id"`
	Until        *time.Time `json:"until,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

// Active reports whether the mute suppresses notifications at time at.
func (m Mute) Active(at time.Time) bool {
	return m.Until == nil || m.Until.After(at)
}

// InboxGroup aggregates the notifications that share one resource, so the
// inbox can render a task/thread as one expandable row with its own unread
// count.
type InboxGroup struct {
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id"`
	Total        int64     `json:"total"`
	Unread       int64     `json:"unread"`
	LatestAt     time.Time `json:"latest_at"`
}

// DueReminder is one assignee's reminder of one due date. ID is derived from
// its kind, both and the card, so the same reminder always has the same id.
type DueReminder struct {
	ID          string
	TenantID    string
	TaskID      string
	TaskTitle   string
	RecipientID string
}
