package event

import (
	"context"
	"encoding/json"
	"strings"
)

// automationPrefix is reserved in event payloads. Only the publisher writes
// these keys, so consumers can trust them.
const automationPrefix = "_automation"

// AutomationCause says which automation run led to an event. The zero value
// means that no automation did.
type AutomationCause struct {
	Rule  string // key of the rule whose action produced the event
	Root  string // key of the rule that started the chain
	Depth int    // rule runs in the chain so far, 1 for the first
}

// Next is the cause of events produced by a run of rule that c triggered.
func (c AutomationCause) Next(rule string) AutomationCause {
	root := c.Root
	if root == "" {
		root = rule
	}
	return AutomationCause{Rule: rule, Root: root, Depth: c.Depth + 1}
}

type automationCauseKey struct{}

// WithAutomationCause marks everything published with ctx as caused by c.
func WithAutomationCause(ctx context.Context, c AutomationCause) context.Context {
	return context.WithValue(ctx, automationCauseKey{}, c)
}

// AutomationCause reads the cause the publisher recorded on the event.
func (e Event) AutomationCause() AutomationCause {
	var p struct {
		Rule  string `json:"_automation"`
		Root  string `json:"_automation_root"`
		Depth int    `json:"_automation_depth"`
	}
	_ = json.Unmarshal(e.Payload, &p)
	return AutomationCause{Rule: p.Rule, Root: p.Root, Depth: p.Depth}
}

// StampAutomationCause returns payload with the cause carried by ctx. Reserved
// keys already in the payload are dropped, so a caller can neither forge a
// cause nor suppress a rule. Every publisher must store the result.
func StampAutomationCause(ctx context.Context, payload json.RawMessage) json.RawMessage {
	cause, caused := ctx.Value(automationCauseKey{}).(AutomationCause)
	fields := map[string]json.RawMessage{}
	if len(payload) > 0 && json.Unmarshal(payload, &fields) != nil {
		return payload // not an object: it cannot hold the keys
	}
	changed := caused
	for key := range fields {
		// encoding/json matches struct fields in any case, so strip any case.
		if strings.HasPrefix(strings.ToLower(key), automationPrefix) {
			delete(fields, key)
			changed = true
		}
	}
	if !changed {
		return payload
	}
	if fields == nil { // the payload was JSON null
		fields = map[string]json.RawMessage{}
	}
	if caused {
		fields[automationPrefix], _ = json.Marshal(cause.Rule)
		fields[automationPrefix+"_root"], _ = json.Marshal(cause.Root)
		fields[automationPrefix+"_depth"], _ = json.Marshal(cause.Depth)
	}
	stamped, err := json.Marshal(fields)
	if err != nil {
		return payload
	}
	return stamped
}
