package automation

// AlertRoute sends a matching task's automation alerts to its recipients.
// Routes are evaluated in order and the first enabled match wins; fields of
// one route are ANDed, values inside a field are ORed.
type AlertRoute struct {
	Enabled     *bool    `json:"enabled,omitempty"` // nil means enabled
	Priorities  []string `json:"priorities,omitempty"`
	TypeKeys    []string `json:"type_keys,omitempty"`
	AssigneeIDs []string `json:"assignee_ids,omitempty"`
	BoardID     string   `json:"board_id,omitempty"`
	Recipients  []string `json:"recipients"`
}

func (r AlertRoute) IsEnabled() bool {
	return r.Enabled == nil || *r.Enabled
}

// HasCriteria reports whether the route is conditional. A route with no
// criteria is a catch-all and should be the last route.
func (r AlertRoute) HasCriteria() bool {
	return len(r.Priorities) > 0 || len(r.TypeKeys) > 0 || len(r.AssigneeIDs) > 0 || r.BoardID != ""
}

// AlertTaskContext is the task projection routing rules match on.
type AlertTaskContext struct {
	TaskID      string   `json:"task_id"`
	BoardID     string   `json:"board_id,omitempty"`
	Priority    string   `json:"priority,omitempty"`
	TypeKey     string   `json:"type_key,omitempty"`
	AssigneeIDs []string `json:"assignee_ids,omitempty"`
}

func containsValue(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func (r AlertRoute) Matches(task AlertTaskContext) bool {
	if len(r.Priorities) > 0 && !containsValue(r.Priorities, task.Priority) {
		return false
	}
	if len(r.TypeKeys) > 0 && !containsValue(r.TypeKeys, task.TypeKey) {
		return false
	}
	if r.BoardID != "" && r.BoardID != task.BoardID {
		return false
	}
	if len(r.AssigneeIDs) > 0 {
		matched := false
		for _, assignee := range task.AssigneeIDs {
			if containsValue(r.AssigneeIDs, assignee) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// MatchAlertRoute returns the first enabled rule with recipients that matches
// the task, or (-1, nil). Callers that only need the recipients should use
// ResolveAlertRecipients, which applies the fallback chain on top.
func MatchAlertRoute(policy ExecutionPolicy, task AlertTaskContext) (int, *AlertRoute) {
	for i := range policy.AlertRouting {
		route := &policy.AlertRouting[i]
		if route.IsEnabled() && len(route.Recipients) > 0 && route.Matches(task) {
			return i, route
		}
	}
	return -1, nil
}

// RoutingCandidate is one entry in the simulated fallback chain.
type RoutingCandidate struct {
	Source     string   `json:"source"`
	Recipients []string `json:"recipients"`
	Used       bool     `json:"used"`
	Reason     string   `json:"reason"`
}

// RoutingSimulation explains how a hypothetical task would be routed.
type RoutingSimulation struct {
	Task          AlertTaskContext   `json:"task"`
	MatchedRule   int                `json:"matched_rule"` // -1 when no rule matched
	Recipients    []string           `json:"recipients"`
	Channels      []string           `json:"channels"`
	FallbackChain []RoutingCandidate `json:"fallback_chain"`
}

// ResolveAlertRecipients applies first-match-wins routing, then the configured
// fallback list (AlertRecipients is the legacy fallback field).
func ResolveAlertRecipients(policy ExecutionPolicy, task AlertTaskContext) []string {
	if _, route := MatchAlertRoute(policy, task); route != nil {
		return route.Recipients
	}
	if len(policy.AlertFallbackRecipients) > 0 {
		return policy.AlertFallbackRecipients
	}
	if len(policy.AlertRecipients) > 0 {
		return policy.AlertRecipients
	}
	return nil
}
