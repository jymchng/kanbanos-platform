package notification

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

// Webhook delivery lifecycle. A delivery is created for every matching
// event and endpoint, retried with backoff until it succeeds or is
// dead-lettered, and kept as a record either way (COVERAGE 23/24).
type WebhookDeliveryStatus string

const (
	WebhookPending    WebhookDeliveryStatus = "pending"
	WebhookDelivering WebhookDeliveryStatus = "delivering"
	WebhookDelivered  WebhookDeliveryStatus = "delivered"
	WebhookRetrying   WebhookDeliveryStatus = "retrying"
	WebhookDeadLetter WebhookDeliveryStatus = "dead_letter"
	WebhookCancelled  WebhookDeliveryStatus = "cancelled"
)

// Terminal reports whether a delivery no longer needs work.
func (s WebhookDeliveryStatus) Terminal() bool {
	return s == WebhookDelivered || s == WebhookDeadLetter || s == WebhookCancelled
}

// WebhookDelivery is one stored delivery attempt record.
type WebhookDelivery struct {
	ID             string                `json:"id"`
	TenantID       string                `json:"tenant_id"`
	EndpointID     string                `json:"endpoint_id"`
	EventID        string                `json:"event_id"`
	EventType      string                `json:"event_type"`
	Payload        json.RawMessage       `json:"payload,omitempty"`
	Status         WebhookDeliveryStatus `json:"status"`
	Attempts       int                   `json:"attempts"`
	MaxAttempts    int                   `json:"max_attempts"`
	NextAttemptAt  time.Time             `json:"next_attempt_at"`
	LastAttemptAt  *time.Time            `json:"last_attempt_at,omitempty"`
	ResponseStatus int                   `json:"response_status"`
	ResponseBody   string                `json:"response_body,omitempty"`
	LastError      string                `json:"last_error,omitempty"`
	DeliveredAt    *time.Time            `json:"delivered_at,omitempty"`
	CreatedAt      time.Time             `json:"created_at"`
	UpdatedAt      time.Time             `json:"updated_at"`

	// TargetURL and Secret are joined from the endpoint when a delivery is
	// claimed; they are never persisted on the delivery row.
	TargetURL      string `json:"-"`
	Secret         string `json:"-"`
	EndpointActive bool   `json:"-"`
}

// Webhook signature headers. Receivers verify the HMAC of
// "<timestamp>.<body>" with the endpoint secret, which also bounds replay.
const (
	WebhookSignatureHeader = "X-KanbanOS-Signature"
	WebhookTimestampHeader = "X-KanbanOS-Timestamp"
	WebhookDeliveryHeader  = "X-KanbanOS-Delivery"
	WebhookEventHeader     = "X-KanbanOS-Event"
	WebhookUserAgent       = "KanbanOS-Webhook/1.0"
)

// SignWebhookPayload returns the value of the signature header:
// "sha256=" + hex(HMAC-SHA256(secret, timestamp + "." + body)).
func SignWebhookPayload(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifyWebhookSignature checks a signature header in constant time.
func VerifyWebhookSignature(secret, timestamp string, body []byte, signature string) bool {
	expected := SignWebhookPayload(secret, timestamp, body)
	return hmac.Equal([]byte(expected), []byte(signature))
}

// WebhookEventMatches reports whether an endpoint subscribed to eventType.
// An empty subscription list means all events; "*" is an explicit wildcard
// and a trailing ".*" matches a prefix (for example "task.*").
func WebhookEventMatches(events []string, eventType string) bool {
	if len(events) == 0 {
		return true
	}
	for _, e := range events {
		if e == eventType || e == "*" {
			return true
		}
		if prefix, ok := strings.CutSuffix(e, "*"); ok && strings.HasPrefix(eventType, prefix) {
			return true
		}
	}
	return false
}
