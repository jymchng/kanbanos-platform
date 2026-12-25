package workflow_test

import (
	"strings"
	"testing"

	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
)

func rule(effect dworkflow.RuleEffect, kind dworkflow.RuleType, values ...string) dworkflow.TransitionRule {
	return dworkflow.TransitionRule{Effect: effect, Type: kind, Values: values}
}

func TestEvaluateRules(t *testing.T) {
	const allow, deny = dworkflow.RuleAllow, dworkflow.RuleDeny
	const role, capability = dworkflow.RuleRole, dworkflow.RuleCapability
	const assignee, reporter = dworkflow.RuleAssignee, dworkflow.RuleReporter
	lead := dworkflow.RuleActor{RoleKeys: []string{"member", "lead"}}

	cases := []struct {
		name    string
		rules   []dworkflow.TransitionRule
		actor   dworkflow.RuleActor
		allowed bool
		matched string
		reason  string
	}{
		{"no rules", nil, dworkflow.RuleActor{}, true, "", ""},
		{"allow role", []dworkflow.TransitionRule{rule(allow, role, "qa", "lead")}, lead, true, "allow:role:lead", ""},
		{"allow role missing", []dworkflow.TransitionRule{rule(allow, role, "qa", "ops")}, lead, false, "", "allowed only for role qa or ops"},
		{"deny role", []dworkflow.TransitionRule{rule(deny, role, "lead")}, lead, false, "deny:role:lead", "denied for role lead"},
		{"deny role not held", []dworkflow.TransitionRule{rule(deny, role, "guest")}, lead, true, "", ""},
		{"allow capability", []dworkflow.TransitionRule{rule(allow, capability, "review")}, dworkflow.RuleActor{Capabilities: []string{"review"}}, true, "allow:capability:review", ""},
		{"a role is not a capability", []dworkflow.TransitionRule{rule(allow, capability, "lead")}, lead, false, "", "allowed only for capability lead"},
		{"deny capability", []dworkflow.TransitionRule{rule(deny, capability, "review")}, dworkflow.RuleActor{Capabilities: []string{"review"}}, false, "deny:capability:review", "denied for capability review"},
		{"allow assignee", []dworkflow.TransitionRule{rule(allow, assignee)}, dworkflow.RuleActor{IsAssignee: true}, true, "allow:assignee", ""},
		{"allow assignee, is reporter", []dworkflow.TransitionRule{rule(allow, assignee)}, dworkflow.RuleActor{IsReporter: true}, false, "", "allowed only for assignees of the task"},
		{"deny assignee", []dworkflow.TransitionRule{rule(deny, assignee)}, dworkflow.RuleActor{IsAssignee: true}, false, "deny:assignee", "denied for assignees of the task"},
		{"allow reporter", []dworkflow.TransitionRule{rule(allow, reporter)}, dworkflow.RuleActor{IsReporter: true}, true, "allow:reporter", ""},
		{"allow reporter, is assignee", []dworkflow.TransitionRule{rule(allow, reporter)}, dworkflow.RuleActor{IsAssignee: true}, false, "", "allowed only for the reporter of the task"},
		{"deny reporter", []dworkflow.TransitionRule{rule(deny, reporter)}, dworkflow.RuleActor{IsReporter: true}, false, "deny:reporter", "denied for the reporter of the task"},
		{"any allow is enough", []dworkflow.TransitionRule{rule(allow, assignee), rule(allow, role, "lead")}, lead, true, "allow:role:lead", ""},
		{"no allow matches", []dworkflow.TransitionRule{rule(allow, assignee), rule(allow, role, "qa")}, lead, false, "", "allowed only for assignees of the task, or role qa"},
		{"deny beats an earlier allow", []dworkflow.TransitionRule{rule(allow, role, "lead"), rule(deny, role, "member")}, lead, false, "deny:role:member", "denied for role member"},
		{"deny beats a later allow", []dworkflow.TransitionRule{rule(deny, role, "member"), rule(allow, role, "lead")}, lead, false, "deny:role:member", "denied for role member"},
		{"unknown kind fails closed", []dworkflow.TransitionRule{rule(allow, role, "lead"), rule(deny, "moon_phase")}, lead, false, "", "unknown rule type"},
		{"unknown effect fails closed", []dworkflow.TransitionRule{rule("permit", role, "lead")}, lead, false, "", "unknown rule effect"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := dworkflow.EvaluateRules(tc.rules, tc.actor)
			if got.Allowed != tc.allowed || got.Matched != tc.matched || !strings.Contains(got.Reason, tc.reason) {
				t.Fatalf("decision = %+v, want allowed=%v matched=%q reason containing %q", got, tc.allowed, tc.matched, tc.reason)
			}
			if !got.Allowed && got.Reason == "" {
				t.Fatal("a denial must have a reason")
			}
		})
	}
}
