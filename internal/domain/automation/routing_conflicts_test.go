package automation

import (
	"fmt"
	"testing"
)

func routeRecipients(id string) []string { return []string{id} }

func warningCodes(warnings []RoutingWarning) []string {
	codes := make([]string, len(warnings))
	for i, warning := range warnings {
		codes[i] = warning.Code
	}
	return codes
}

func equalCodes(got []string, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestAnalyzeAlertRoutingConflictClasses(t *testing.T) {
	disabled := enabled(false)
	cases := []struct {
		name   string
		routes []AlertRoute
		want   []string
	}{
		{
			name:   "missing catch-all",
			routes: []AlertRoute{{Priorities: []string{"high"}, Recipients: routeRecipients("a")}},
			want:   []string{WarningMissingCatchAll},
		},
		{
			name: "exact duplicate",
			routes: []AlertRoute{
				{TypeKeys: []string{"bug"}, Recipients: routeRecipients("a")},
				{TypeKeys: []string{"bug"}, Recipients: routeRecipients("b")},
				{Recipients: routeRecipients("c")},
			},
			want: []string{WarningDuplicateRule},
		},
		{
			name: "unreachable subset",
			routes: []AlertRoute{
				{Priorities: []string{"high", "low"}, Recipients: routeRecipients("a")},
				{Priorities: []string{"high"}, Recipients: routeRecipients("b")},
				{Recipients: routeRecipients("c")},
			},
			want: []string{WarningUnreachableRule},
		},
		{
			name: "overlapping matches",
			routes: []AlertRoute{
				{Priorities: []string{"high"}, Recipients: routeRecipients("a")},
				{TypeKeys: []string{"bug"}, Recipients: routeRecipients("b")},
				{Recipients: routeRecipients("c")},
			},
			want: []string{WarningOverlapping},
		},
		{
			name: "misplaced catch-all",
			routes: []AlertRoute{
				{Recipients: routeRecipients("a")},
				{Priorities: []string{"high"}, Recipients: routeRecipients("b")},
			},
			want: []string{WarningUnreachableRule, WarningMisplacedCatch},
		},
		{
			name: "disabled rules do not conflict",
			routes: []AlertRoute{
				{Enabled: disabled, Priorities: []string{"high"}, Recipients: routeRecipients("a")},
				{Enabled: disabled, Priorities: []string{"high"}, Recipients: routeRecipients("b")},
				{Priorities: []string{"low"}, Recipients: routeRecipients("c")},
				{Recipients: routeRecipients("d")},
			},
			want: nil,
		},
		{
			name: "clean disjoint rules with catch-all last",
			routes: []AlertRoute{
				{Priorities: []string{"high"}, Recipients: routeRecipients("a")},
				{Priorities: []string{"low"}, Recipients: routeRecipients("b")},
				{Recipients: routeRecipients("c")},
			},
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := warningCodes(AnalyzeAlertRouting(ExecutionPolicy{AlertRouting: tc.routes}))
			if !equalCodes(got, tc.want) {
				t.Fatalf("warnings = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAnalyzeAlertRoutingMessagesNameRules(t *testing.T) {
	warnings := AnalyzeAlertRouting(ExecutionPolicy{AlertRouting: []AlertRoute{
		{Priorities: []string{"high"}, Recipients: routeRecipients("a")},
		{Priorities: []string{"high"}, Recipients: routeRecipients("b")},
	}})
	if len(warnings) != 2 {
		t.Fatalf("warnings = %+v, want duplicate + missing catch-all", warnings)
	}
	if warnings[0].RuleIndex != 1 || warnings[0].RelatedIndex != 0 {
		t.Errorf("duplicate indexes = %+v, want rule 1 related to 0", warnings[0])
	}
	if warnings[0].Message == "" || warnings[1].Code != WarningMissingCatchAll {
		t.Errorf("warnings = %+v", warnings)
	}
}

func TestAnalyzeAlertRoutingCapsRules(t *testing.T) {
	routes := make([]AlertRoute, MaxAlertRoutingRules+1)
	for i := range routes {
		routes[i] = AlertRoute{Priorities: []string{fmt.Sprintf("p%d", i)}, Recipients: []string{"a"}}
	}
	warnings := AnalyzeAlertRouting(ExecutionPolicy{AlertRouting: routes})
	found := false
	for _, warning := range warnings {
		if warning.Code == WarningTooManyRules {
			found = true
		}
	}
	if !found {
		t.Errorf("warnings = %v, want %s", warningCodes(warnings), WarningTooManyRules)
	}

	routes = routes[:MaxAlertRoutingRules]
	for _, warning := range AnalyzeAlertRouting(ExecutionPolicy{AlertRouting: routes}) {
		if warning.Code == WarningTooManyRules {
			t.Errorf("cap warning at exactly the limit: %+v", warning)
		}
	}
}
