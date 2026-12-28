package notification

import "time"

// Email delivery lifecycle. An email is queued for every routed event, sent
// by the worker, retried with backoff until it succeeds or is dead-lettered,
// and kept as an audit record either way.
type EmailDeliveryStatus string

const (
	EmailPending    EmailDeliveryStatus = "pending"
	EmailDelivering EmailDeliveryStatus = "delivering"
	EmailDelivered  EmailDeliveryStatus = "delivered"
	EmailRetrying   EmailDeliveryStatus = "retrying"
	EmailDeadLetter EmailDeliveryStatus = "dead_letter"
	EmailCancelled  EmailDeliveryStatus = "cancelled"
)

// Terminal reports whether a delivery no longer needs work.
func (s EmailDeliveryStatus) Terminal() bool {
	return s == EmailDelivered || s == EmailDeadLetter || s == EmailCancelled
}

// EmailDelivery is one queued email and the record of its attempts. The
// rendered subject and bodies are stored with it so a delivery is
// reproducible from the record alone, even after templates change.
type EmailDelivery struct {
	ID            string              `json:"id"`
	TenantID      string              `json:"tenant_id"`
	RecipientID   string              `json:"recipient_id"`
	ToAddress     string              `json:"to_address"`
	EventType     string              `json:"event_type"`
	Subject       string              `json:"subject"`
	TextBody      string              `json:"text_body,omitempty"`
	HTMLBody      string              `json:"html_body,omitempty"`
	Status        EmailDeliveryStatus `json:"status"`
	Attempts      int                 `json:"attempts"`
	MaxAttempts   int                 `json:"max_attempts"`
	NextAttemptAt time.Time           `json:"next_attempt_at"`
	LastAttemptAt *time.Time          `json:"last_attempt_at,omitempty"`
	LastError     string              `json:"last_error,omitempty"`
	DeliveredAt   *time.Time          `json:"delivered_at,omitempty"`
	CreatedAt     time.Time           `json:"created_at"`
	UpdatedAt     time.Time           `json:"updated_at"`
	// What the email is about; it decides who may still receive and list it.
	ResourceType string `json:"-"`
	ResourceID   string `json:"-"`
}
