package main

import (
	"strings"
	"testing"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
)

func TestWriteGroupsCardsThatLoseTheSame(t *testing.T) {
	ann := apppolicy.ReportIdentity{ID: "u1", TenantID: "t1", Type: "human", Name: "ann", Status: "active"}
	entry := func(kind, label string, actions ...string) apppolicy.LostAccess {
		return apppolicy.LostAccess{Identity: ann, Actions: actions,
			Resource: apppolicy.ReportResource{Kind: kind, Label: label, Res: dpolicy.Resource{ID: "id-" + label}}}
	}
	var b strings.Builder
	if err := write(&b, &apppolicy.AccessChanges{Checked: 3, Lost: []apppolicy.LostAccess{
		entry("board", "Ops", "configure"), entry("task", "#1", "edit"), entry("task", "#2", "edit"), entry("task", "#3", "edit", "assign"),
	}, Stale: []apppolicy.StaleMembership{{Identity: ann, NodeID: "n-gone", RoleKeys: []string{"member"}}}}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`human "ann" (u1, active) in tenant t1`, `board     "Ops" (id-Ops): configure`,
		"task      #1 #2: edit\n", "task      #3: edit, assign\n", "1 of 3 identities lose access", "node n-gone: roles member",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q in:\n%s", want, b.String())
		}
	}
	b.Reset()
	if err := write(&b, &apppolicy.AccessChanges{Checked: 3}); err != nil || !strings.Contains(b.String(), "No identity loses access") {
		t.Errorf("empty report: %v\n%s", err, b.String())
	}
}
