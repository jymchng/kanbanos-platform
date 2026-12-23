package automation

import "fmt"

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

// RoutingWarning is a non-blocking problem in an ordered rule list.
type RoutingWarning struct {
	Code         string `json:"code"`
	RuleIndex    int    `json:"rule_index"`    // -1 for list-level warnings
	RelatedIndex int    `json:"related_index"` // -1 when not applicable
	Message      string `json:"message"`
}

const (
	WarningUnreachableRule = "unreachable_rule"
	WarningDuplicateRule   = "duplicate_rule"
	WarningOverlapping     = "overlapping_rules"
	WarningMissingCatchAll = "missing_catch_all"
	WarningMisplacedCatch  = "misplaced_catch_all"
	WarningTooManyRules    = "too_many_rules"
)

// MaxAlertRoutingRules bounds the O(n^2) conflict analysis and the policy JSON.
const MaxAlertRoutingRules = 100

func stringSet(values []string) map[string]bool {
	set := map[string]bool{}
	for _, value := range values {
		set[value] = true
	}
	return set
}

func subsetOf(later, earlier []string) bool {
	if len(later) == 0 {
		return false
	}
	allowed := stringSet(earlier)
	for _, value := range later {
		if !allowed[value] {
			return false
		}
	}
	return true
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := stringSet(a)
	for _, value := range b {
		if !set[value] {
			return false
		}
	}
	return true
}

func intersects(a, b []string) bool {
	set := stringSet(a)
	for _, value := range b {
		if set[value] {
			return true
		}
	}
	return false
}

func isCatchAll(route AlertRoute) bool { return !route.HasCriteria() }

func sameCriteria(a, b AlertRoute) bool {
	return sameSet(a.Priorities, b.Priorities) && sameSet(a.TypeKeys, b.TypeKeys) &&
		sameSet(a.AssigneeIDs, b.AssigneeIDs) && a.BoardID == b.BoardID
}

// criteriaSubset reports whether every task matching later also matches
// earlier. Assignees are ORed within a rule, so later's list must be a subset
// of earlier's.
func criteriaSubset(later, earlier AlertRoute) bool {
	if len(earlier.Priorities) > 0 && !subsetOf(later.Priorities, earlier.Priorities) {
		return false
	}
	if len(earlier.TypeKeys) > 0 && !subsetOf(later.TypeKeys, earlier.TypeKeys) {
		return false
	}
	if len(earlier.AssigneeIDs) > 0 && !subsetOf(later.AssigneeIDs, earlier.AssigneeIDs) {
		return false
	}
	if earlier.BoardID != "" && later.BoardID != earlier.BoardID {
		return false
	}
	return true
}

// criteriaOverlap reports whether some task could match both rules. Priority,
// type and board are single-valued; assignees can stack on one card, so an
// assignee filter never makes two rules disjoint.
func criteriaOverlap(a, b AlertRoute) bool {
	if a.BoardID != "" && b.BoardID != "" && a.BoardID != b.BoardID {
		return false
	}
	if len(a.Priorities) > 0 && len(b.Priorities) > 0 && !intersects(a.Priorities, b.Priorities) {
		return false
	}
	if len(a.TypeKeys) > 0 && len(b.TypeKeys) > 0 && !intersects(a.TypeKeys, b.TypeKeys) {
		return false
	}
	return true
}

// AnalyzeAlertRouting statically checks the ordered rules for unreachable
// rules, exact duplicates, overlapping matches and catch-all problems. It is
// advisory only: the returned warnings never block saving.
func AnalyzeAlertRouting(policy ExecutionPolicy) []RoutingWarning {
	warnings := []RoutingWarning{}
	rules := policy.AlertRouting
	if len(rules) > MaxAlertRoutingRules {
		warnings = append(warnings, RoutingWarning{
			Code: WarningTooManyRules, RuleIndex: -1, RelatedIndex: -1,
			Message: fmt.Sprintf("only the first %d rules are analyzed; split the rule set", MaxAlertRoutingRules),
		})
		rules = rules[:MaxAlertRoutingRules]
	}
	type indexed struct {
		index int
		route AlertRoute
	}
	enabled := []indexed{}
	for index, route := range rules {
		if route.IsEnabled() {
			enabled = append(enabled, indexed{index: index, route: route})
		}
	}
	// An empty or fully disabled list has nothing to conflict: fallback
	// recipients are the normal outcome, so do not nag about a catch-all.
	if len(enabled) == 0 {
		return warnings
	}
	seenPairs := map[[2]int]bool{}

	for position, current := range enabled {
		for _, earlier := range enabled[:position] {
			pair := [2]int{earlier.index, current.index}
			if isCatchAll(earlier.route) {
				warnings = append(warnings, RoutingWarning{
					Code: WarningUnreachableRule, RuleIndex: current.index, RelatedIndex: earlier.index,
					Message: fmt.Sprintf("rule %d can never fire: catch-all rule %d already matches every task",
						current.index+1, earlier.index+1),
				})
				break
			}
			if sameCriteria(earlier.route, current.route) {
				note := "same criteria"
				if !sameSet(earlier.route.Recipients, current.route.Recipients) {
					note = "same criteria but different recipients"
				}
				warnings = append(warnings, RoutingWarning{
					Code: WarningDuplicateRule, RuleIndex: current.index, RelatedIndex: earlier.index,
					Message: fmt.Sprintf("rule %d duplicates rule %d (%s); only the first can win",
						current.index+1, earlier.index+1, note),
				})
				break
			}
			if criteriaSubset(current.route, earlier.route) {
				warnings = append(warnings, RoutingWarning{
					Code: WarningUnreachableRule, RuleIndex: current.index, RelatedIndex: earlier.index,
					Message: fmt.Sprintf("rule %d can never fire: rule %d matches every task it matches",
						current.index+1, earlier.index+1),
				})
				break
			}
			if !isCatchAll(current.route) && !seenPairs[pair] && criteriaOverlap(current.route, earlier.route) {
				seenPairs[pair] = true
				warnings = append(warnings, RoutingWarning{
					Code: WarningOverlapping, RuleIndex: current.index, RelatedIndex: earlier.index,
					Message: fmt.Sprintf("rule %d overlaps rule %d; tasks matching both go to rule %d",
						current.index+1, earlier.index+1, earlier.index+1),
				})
			}
		}
	}

	for position, current := range enabled {
		if !isCatchAll(current.route) {
			continue
		}
		if position != len(enabled)-1 {
			warnings = append(warnings, RoutingWarning{
				Code: WarningMisplacedCatch, RuleIndex: current.index, RelatedIndex: -1,
				Message: fmt.Sprintf("catch-all rule %d is not the last enabled rule; later rules are unreachable",
					current.index+1),
			})
		}
	}
	hasCatchAll := false
	for _, item := range enabled {
		if isCatchAll(item.route) {
			hasCatchAll = true
		}
	}
	if !hasCatchAll {
		warnings = append(warnings, RoutingWarning{
			Code: WarningMissingCatchAll, RuleIndex: -1, RelatedIndex: -1,
			Message: "no catch-all rule: tasks matching no rule use the fallback recipients",
		})
	}
	return warnings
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
