package workflow_test

import (
	"testing"

	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
)

func TestRequiresApproval(t *testing.T) {
	def := &dworkflow.Definition{Document: dworkflow.DefinitionDocument{
		Transitions: []dworkflow.Transition{
			{Key: "approve", FromKey: "review", ToKey: "done", RequiredPermissions: []string{"approve"}},
			{Key: "sign", FromKey: "signoff", ToKey: "done", Guards: []dworkflow.Guard{{Type: dworkflow.GuardApprovalCount}}},
			{Key: "plain", FromKey: "open", ToKey: "closed"},
		},
	}}
	cases := []struct {
		name       string
		def        *dworkflow.Definition
		state      string
		permission string
		want       bool
	}{
		{"approve permission", def, "review", "approve", true},
		{"different permission", def, "review", "edit", false},
		{"approval guard", def, "signoff", "edit", true},
		{"no approval", def, "open", "approve", false},
		{"unknown state", def, "missing", "approve", false},
		{"nil definition", nil, "review", "approve", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := dworkflow.RequiresApproval(tc.def, tc.state, tc.permission); got != tc.want {
				t.Fatalf("RequiresApproval(%s, %q) = %v, want %v", tc.state, tc.permission, got, tc.want)
			}
		})
	}
}
