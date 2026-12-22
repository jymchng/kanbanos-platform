package automation

import "testing"

func enabled(value bool) *bool { return &value }

func TestResolveAlertRecipientsFirstMatchWins(t *testing.T) {
	policy := ExecutionPolicy{
		AlertRouting: []AlertRoute{
			{Priorities: []string{"critical"}, Recipients: []string{"oncall"}},
			{TypeKeys: []string{"bug"}, Recipients: []string{"bug-team"}},
			{BoardID: "board-1", Recipients: []string{"board-owner"}},
			{Recipients: []string{"catch-all"}},
		},
	}
	task := AlertTaskContext{Priority: "critical", TypeKey: "bug", BoardID: "board-1"}
	if got := ResolveAlertRecipients(policy, task); len(got) != 1 || got[0] != "oncall" {
		t.Errorf("overlapping rules = %v, want the first match oncall", got)
	}

	task.Priority = "high"
	if got := ResolveAlertRecipients(policy, task); len(got) != 1 || got[0] != "bug-team" {
		t.Errorf("second rule = %v, want bug-team", got)
	}

	task.TypeKey = "task"
	if got := ResolveAlertRecipients(policy, task); len(got) != 1 || got[0] != "board-owner" {
		t.Errorf("board rule = %v, want board-owner", got)
	}
}

func TestResolveAlertRecipientsSkipsDisabled(t *testing.T) {
	policy := ExecutionPolicy{
		AlertRouting: []AlertRoute{
			{Enabled: enabled(false), Priorities: []string{"high"}, Recipients: []string{"disabled"}},
			{Priorities: []string{"high"}, Recipients: []string{"enabled"}},
		},
	}
	got := ResolveAlertRecipients(policy, AlertTaskContext{Priority: "high"})
	if len(got) != 1 || got[0] != "enabled" {
		t.Errorf("recipients = %v, want the enabled rule", got)
	}
}

func TestMatchAlertRouteFirstMatchAndDisabled(t *testing.T) {
	policy := ExecutionPolicy{
		AlertRouting: []AlertRoute{
			{Enabled: enabled(false), Priorities: []string{"high"}, Recipients: []string{"disabled"}},
			{Priorities: []string{"high"}, Recipients: []string{"first"}},
			{Recipients: []string{"second"}},
		},
	}
	index, route := MatchAlertRoute(policy, AlertTaskContext{Priority: "high"})
	if index != 1 || route == nil || route.Recipients[0] != "first" {
		t.Errorf("match = %d %+v, want rule 1 first", index, route)
	}
	index, route = MatchAlertRoute(policy, AlertTaskContext{Priority: "low"})
	if index != 2 || route == nil || route.Recipients[0] != "second" {
		t.Errorf("fallback match = %d %+v, want catch-all rule 2", index, route)
	}
}

func TestResolveAlertRecipientsFallback(t *testing.T) {
	policy := ExecutionPolicy{
		AlertRouting:            []AlertRoute{{Priorities: []string{"critical"}, Recipients: []string{"oncall"}}},
		AlertFallbackRecipients: []string{"fallback"},
		AlertRecipients:         []string{"legacy"},
	}
	if got := ResolveAlertRecipients(policy, AlertTaskContext{Priority: "low"}); len(got) != 1 || got[0] != "fallback" {
		t.Errorf("fallback = %v, want fallback", got)
	}
	policy.AlertFallbackRecipients = nil
	if got := ResolveAlertRecipients(policy, AlertTaskContext{Priority: "low"}); len(got) != 1 || got[0] != "legacy" {
		t.Errorf("legacy fallback = %v, want legacy", got)
	}
	policy.AlertRecipients = nil
	if got := ResolveAlertRecipients(policy, AlertTaskContext{Priority: "low"}); got != nil {
		t.Errorf("empty fallback = %v, want nil", got)
	}
}
