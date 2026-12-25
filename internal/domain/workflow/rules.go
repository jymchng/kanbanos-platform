package workflow

import (
	"fmt"
	"strings"
)

// RuleEffect says what a matching transition rule does.
type RuleEffect string

const (
	RuleAllow RuleEffect = "allow"
	RuleDeny  RuleEffect = "deny"
)

// RuleType enumerates who a transition rule matches. Like guards, rules are
// interpreted and never evaluate code; guards judge the task, rules judge the
// actor.
type RuleType string

const (
	RuleRole       RuleType = "role"
	RuleAssignee   RuleType = "assignee"
	RuleReporter   RuleType = "reporter"
	RuleCapability RuleType = "capability"
)

// TransitionRule allows or denies the actors it matches. Values lists role or
// capability keys (any one matches); assignee and reporter take none.
type TransitionRule struct {
	Effect RuleEffect `json:"effect"`
	Type   RuleType   `json:"type"`
	Values []string   `json:"values,omitempty"`
}

// Validate checks the rule's shape. Unknown effects and kinds are errors, so
// a typo cannot publish a rule that silently does nothing.
func (r TransitionRule) Validate() error {
	if r.Effect != RuleAllow && r.Effect != RuleDeny {
		return fmt.Errorf("unknown rule effect %q (want allow or deny)", string(r.Effect))
	}
	switch r.Type {
	case RuleRole, RuleCapability:
		if len(r.Values) == 0 {
			return fmt.Errorf("a %s rule needs values", r.Type)
		}
		for _, v := range r.Values {
			if v == "" || strings.TrimSpace(v) != v {
				return fmt.Errorf("a %s rule has a blank or padded value %q", r.Type, v)
			}
		}
	case RuleAssignee, RuleReporter:
		if len(r.Values) > 0 {
			return fmt.Errorf("a %s rule takes no values", r.Type)
		}
	default:
		return fmt.Errorf("unknown rule type %q", string(r.Type))
	}
	return nil
}

// RuleActor is the actor as rules see it, relative to one task.
type RuleActor struct {
	RoleKeys     []string
	Capabilities []string
	IsAssignee   bool
	IsReporter   bool
}

// RuleDecision explains the outcome of a rule set. Matched names the rule
// that decided, for example "deny:role:contractor".
type RuleDecision struct {
	Allowed bool
	Reason  string
	Matched string
}

// EvaluateRules decides whether actor passes a transition's rules:
//
//  1. a malformed or unknown rule denies everyone (fail closed);
//  2. any matching deny rule denies, whatever the allow rules say;
//  3. if there are allow rules, at least one must match;
//  4. otherwise the transition is allowed.
//
// Rule order never matters. Reasons speak only about the caller and the rule,
// never about who the assignee or reporter is.
func EvaluateRules(rules []TransitionRule, actor RuleActor) RuleDecision {
	for _, r := range rules {
		if err := r.Validate(); err != nil {
			return RuleDecision{Reason: "invalid transition rule: " + err.Error()}
		}
	}
	matched := ""
	wanted := []string{}
	for _, r := range rules {
		value, ok := r.match(actor)
		if r.Effect == RuleDeny {
			if ok {
				return RuleDecision{Reason: "denied for " + r.describe(value), Matched: r.name(value)}
			}
			continue
		}
		wanted = append(wanted, r.describe(strings.Join(r.Values, " or ")))
		if ok && matched == "" {
			matched = r.name(value)
		}
	}
	if len(wanted) > 0 && matched == "" {
		return RuleDecision{Reason: "allowed only for " + strings.Join(wanted, ", or ")}
	}
	return RuleDecision{Allowed: true, Matched: matched}
}

// match returns the actor's own value that satisfied the rule.
func (r TransitionRule) match(actor RuleActor) (string, bool) {
	switch r.Type {
	case RuleRole:
		return firstCommon(r.Values, actor.RoleKeys)
	case RuleCapability:
		return firstCommon(r.Values, actor.Capabilities)
	case RuleAssignee:
		return "", actor.IsAssignee
	case RuleReporter:
		return "", actor.IsReporter
	}
	return "", false
}

func (r TransitionRule) describe(value string) string {
	switch r.Type {
	case RuleAssignee:
		return "assignees of the task"
	case RuleReporter:
		return "the reporter of the task"
	}
	return string(r.Type) + " " + value
}

func (r TransitionRule) name(value string) string {
	name := string(r.Effect) + ":" + string(r.Type)
	if value != "" {
		name += ":" + value
	}
	return name
}

func firstCommon(want, have []string) (string, bool) {
	for _, w := range want {
		for _, h := range have {
			if w == h {
				return w, true
			}
		}
	}
	return "", false
}
