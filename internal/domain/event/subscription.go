package event

import (
	"encoding/json"
	"strings"
	"time"
)

// SubscriptionStatus is the lifecycle of an agent event subscription.
type SubscriptionStatus string

const (
	SubscriptionActive SubscriptionStatus = "active"
	SubscriptionPaused SubscriptionStatus = "paused"
)

// Valid reports whether the status is one of the known values.
func (s SubscriptionStatus) Valid() bool {
	switch s {
	case SubscriptionActive, SubscriptionPaused:
		return true
	default:
		return false
	}
}

// Subscription is an agent-scoped, cursor-based filter over the domain event
// stream. Deliveries are persisted separately (Delivery) so a subscriber can
// poll with replay, acknowledge what it processed, and reconnect without
// losing events.
type Subscription struct {
	ID         string             `json:"id"`
	TenantID   string             `json:"tenant_id"`
	IdentityID string             `json:"identity_id"`
	Name       string             `json:"name"`
	EventTypes []string           `json:"event_types"`
	BoardID    *string            `json:"board_id,omitempty"`
	TaskID     *string            `json:"task_id,omitempty"`
	Cursor     int64              `json:"cursor"`
	Status     SubscriptionStatus `json:"status"`
	CreatedAt  time.Time          `json:"created_at"`
	UpdatedAt  time.Time          `json:"updated_at"`
	ExpiresAt  *time.Time         `json:"expires_at,omitempty"`

	// Delivery is the push target; nil means poll and SSE only.
	Delivery *DeliveryTarget `json:"delivery,omitempty"`

	// Derived delivery statistics (filled by the service, not stored).
	PendingDeliveries int64 `json:"pending_deliveries"`
	LagEvents         int64 `json:"lag_events"`
}

// DeliveryUDS pushes deliveries to a Unix domain socket.
const DeliveryUDS = "uds"

// Connection states of a push target.
const (
	DeliveryPending   = "pending"   // waiting for the worker to connect
	DeliveryConnected = "connected" // handshake done, events are pushed
	DeliveryRetrying  = "retrying"  // the last connection failed or was lost
	DeliveryStopped   = "stopped"   // paused, expired or owner disabled
)

// DeliveryTarget is where and how a subscription's events are pushed.
type DeliveryTarget struct {
	Type        string     `json:"type"`
	Path        string     `json:"path"`
	State       string     `json:"state"`
	ConnectedAt *time.Time `json:"connected_at,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
	// Secret authenticates the connection. It is present only in the response
	// that set the target.
	Secret string `json:"secret,omitempty"`
	// Generation counts target changes; the secret depends on it.
	Generation int64 `json:"-"`
}

// Expired reports whether the subscription is past its expiry at now.
func (s Subscription) Expired(now time.Time) bool {
	return s.ExpiresAt != nil && !s.ExpiresAt.After(now)
}

// Active reports whether the subscription is active and not expired.
func (s Subscription) Active(now time.Time) bool {
	return s.Status == SubscriptionActive && !s.Expired(now)
}

// Delivery is one event fanned out to one subscription. It is the unit of
// replay and acknowledgement.
type Delivery struct {
	ID             string          `json:"id"`
	SubscriptionID string          `json:"subscription_id"`
	TenantID       string          `json:"tenant_id"`
	EventSeq       int64           `json:"event_seq"`
	EventID        string          `json:"event_id"`
	EventType      string          `json:"event_type"`
	AggregateType  string          `json:"aggregate_type"`
	AggregateID    string          `json:"aggregate_id"`
	ActorType      string          `json:"actor_type"`
	ActorID        string          `json:"actor_id"`
	Payload        json.RawMessage `json:"payload,omitempty"`
	OccurredAt     time.Time       `json:"occurred_at"`
	DeliveredAt    time.Time       `json:"delivered_at"`
	AckedAt        *time.Time      `json:"acked_at,omitempty"`
}

// Acked reports whether the delivery has been acknowledged.
func (d Delivery) Acked() bool { return d.AckedAt != nil }

// filterAliases maps convenience filter names to concrete event-type
// prefixes. The event vocabulary is extensible, so aliases are the only
// special names; everything else matches exactly (or by trailing ".*").
var filterAliases = map[string][]string{
	// A board activity filter follows the merged board feed: task work,
	// board changes, comments and agent presence.
	"board.activity": {"task.", "board.", "comment.", "agent.presence"},
	// Review and comment shorthand used by agent manifests.
	"task.reviewed":  {"task.review."},
	"task.commented": {"comment."},
}

// MatchesEventType reports whether eventType passes the subscription's
// filters. Empty filters match everything; "*" matches everything; a
// trailing ".*" matches a prefix; aliases (see filterAliases) expand to
// prefixes.
func MatchesEventType(filters []string, eventType string) bool {
	if len(filters) == 0 {
		return true
	}
	for _, raw := range filters {
		f := strings.TrimSpace(raw)
		if f == "" {
			continue
		}
		if f == "*" || f == eventType {
			return true
		}
		candidates := []string{f}
		if aliases, ok := filterAliases[f]; ok {
			candidates = aliases
		}
		for _, c := range candidates {
			if c == eventType {
				return true
			}
			if strings.HasSuffix(c, ".*") && strings.HasPrefix(eventType, strings.TrimSuffix(c, "*")) {
				return true
			}
			if strings.HasSuffix(c, ".") && strings.HasPrefix(eventType, c) {
				return true
			}
		}
	}
	return false
}

// Matches reports whether evt should be delivered to the subscription.
// boardID is the board resolved for the event aggregate ("" when unknown);
// it lets a board filter match task events whose payload carries no board.
func (s Subscription) Matches(evt Event, boardID string, now time.Time) bool {
	if s.TenantID != evt.TenantID || !s.Active(now) {
		return false
	}
	if !MatchesEventType(s.EventTypes, evt.Type) {
		return false
	}
	if s.TaskID != nil && *s.TaskID != "" && !eventTaskMatches(evt, *s.TaskID) {
		return false
	}
	if s.BoardID != nil && *s.BoardID != "" && !eventBoardMatches(evt, *s.BoardID, boardID) {
		return false
	}
	return true
}

func eventTaskMatches(evt Event, taskID string) bool {
	if evt.AggregateType == "task" && evt.AggregateID == taskID {
		return true
	}
	return payloadString(evt.Payload, "task_id") == taskID
}

func eventBoardMatches(evt Event, boardID, resolvedBoardID string) bool {
	if evt.AggregateType == "board" && evt.AggregateID == boardID {
		return true
	}
	if resolvedBoardID != "" && resolvedBoardID == boardID {
		return true
	}
	return payloadString(evt.Payload, "board_id") == boardID
}

func payloadString(raw json.RawMessage, key string) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	v, _ := m[key].(string)
	return v
}
