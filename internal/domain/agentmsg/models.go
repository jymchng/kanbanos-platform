// Package agentmsg defines agent endpoints, agent-to-agent messages and the
// tickets used to open direct connections between agents.
package agentmsg

import (
	"encoding/json"
	"time"
)

// EndpointKind says how an endpoint is reached.
type EndpointKind string

const (
	// EndpointUDS is a Unix domain socket on the endpoint's host.
	EndpointUDS EndpointKind = "uds"
	// EndpointRelay is reachable only through KanbanOS messages.
	EndpointRelay EndpointKind = "relay"
)

func (k EndpointKind) Valid() bool { return k == EndpointUDS || k == EndpointRelay }

// Endpoint is one address an identity published. Address is data for other
// agents: the platform validates its shape and never opens it.
type Endpoint struct {
	ID           string       `json:"id"`
	TenantID     string       `json:"tenant_id"`
	IdentityID   string       `json:"identity_id"`
	IdentityType string       `json:"identity_type"`
	Username     string       `json:"username"`
	DisplayName  string       `json:"display_name"`
	Kind         EndpointKind `json:"kind"`
	Address      string       `json:"address"`
	HostID       string       `json:"host_id"`
	SessionLabel string       `json:"session_label"`
	Capabilities []string     `json:"capabilities"`
	CreatedAt    time.Time    `json:"created_at"`
	RenewedAt    time.Time    `json:"renewed_at"`
	ExpiresAt    time.Time    `json:"expires_at"`
}

// EndpointFilter narrows an endpoint lookup; empty fields match everything.
type EndpointFilter struct {
	IdentityID string
	Username   string
	HostID     string
	Capability string
	Kind       EndpointKind
}

// TopicSubscription makes an identity a recipient of a topic's messages.
type TopicSubscription struct {
	Topic     string    `json:"topic"`
	CreatedAt time.Time `json:"created_at"`
}

// MessageKind classifies a message.
type MessageKind string

const (
	KindRequest MessageKind = "request"
	KindReply   MessageKind = "reply"
	KindEvent   MessageKind = "event"
)

func (k MessageKind) Valid() bool { return k == KindRequest || k == KindReply || k == KindEvent }

// Party describes the identity behind a message or ticket.
type Party struct {
	IdentityID  string `json:"identity_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Type        string `json:"type"`
}

// Message is a message as its recipient sees it.
type Message struct {
	ID string `json:"id"`
	// Seq orders the recipient's mailbox and is the read cursor.
	Seq           int64       `json:"seq"`
	Kind          MessageKind `json:"kind"`
	Sender        Party       `json:"sender"`
	EndpointID    *string     `json:"endpoint_id,omitempty"`
	Topic         *string     `json:"topic,omitempty"`
	ReplyTo       *string     `json:"reply_to,omitempty"`
	CorrelationID string      `json:"correlation_id,omitempty"`
	TaskID        *string     `json:"task_id,omitempty"`
	// IdempotencyKey is the sender's own key, so a recipient reached over two
	// paths can drop the duplicate.
	IdempotencyKey *string         `json:"idempotency_key,omitempty"`
	Body           json.RawMessage `json:"body"`
	CreatedAt      time.Time       `json:"created_at"`
	ExpiresAt      time.Time       `json:"expires_at"`
}

// Receipt tells the sender what happened to a message.
type Receipt struct {
	ID         string    `json:"id"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Recipients int       `json:"recipients"`
	// Skipped counts topic subscribers whose mailbox was full.
	Skipped int `json:"skipped"`
	// Duplicate is set when the idempotency key matched an earlier message.
	Duplicate bool `json:"duplicate"`
}

// Ack confirms that the caller processed a message.
type Ack struct {
	MessageID string    `json:"message_id"`
	AckedAt   time.Time `json:"acked_at"`
}

// Ticket lets its sender prove its identity to one endpoint.
type Ticket struct {
	Ticket     string    `json:"ticket"`
	EndpointID string    `json:"endpoint_id"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// VerifiedTicket is what the receiving endpoint learns from a valid ticket.
type VerifiedTicket struct {
	TicketID   string    `json:"ticket_id"`
	EndpointID string    `json:"endpoint_id"`
	Sender     Party     `json:"sender"`
	IssuedAt   time.Time `json:"issued_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}
