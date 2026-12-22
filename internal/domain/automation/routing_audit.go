package automation

import (
	"encoding/json"
	"time"
)

// RoutingSnapshot is the audited part of an execution policy: ordered alert
// routing rules plus fallback recipients.
type RoutingSnapshot struct {
	Routing            []AlertRoute `json:"alert_routing"`
	FallbackRecipients []string     `json:"alert_fallback_recipients"`
}

// RoutingSnapshotOf normalizes a policy so nil and empty slices compare equal.
func RoutingSnapshotOf(policy ExecutionPolicy) RoutingSnapshot {
	routing := policy.AlertRouting
	if routing == nil {
		routing = []AlertRoute{}
	}
	fallback := policy.AlertFallbackRecipients
	if fallback == nil {
		fallback = []string{}
	}
	return RoutingSnapshot{Routing: routing, FallbackRecipients: fallback}
}

// Equal compares the snapshots as JSON, so rule order and every field count.
func (s RoutingSnapshot) Equal(other RoutingSnapshot) bool {
	left, _ := json.Marshal(s)
	right, _ := json.Marshal(other)
	return string(left) == string(right)
}

// RoutingAudit is one recorded routing/fallback change.
type RoutingAudit struct {
	ID           string          `json:"id"`
	TenantID     string          `json:"tenant_id"`
	AutomationID string          `json:"automation_id"`
	ActorID      string          `json:"actor_id"`
	ActorType    string          `json:"actor_type,omitempty"`
	Before       RoutingSnapshot `json:"before"`
	After        RoutingSnapshot `json:"after"`
	ChangedAt    time.Time       `json:"changed_at"`
}

// RoutingAuditFilter narrows the audit log.
type RoutingAuditFilter struct {
	ActorID string
	From    *time.Time
	To      *time.Time
}
