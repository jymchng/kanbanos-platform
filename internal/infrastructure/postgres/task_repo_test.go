package postgres

import (
	"testing"

	dtask "github.com/kanbanos/platform/internal/domain/task"
)

func TestHasNarrowingTaskFilters(t *testing.T) {
	board := "e0000000-0000-4000-8000-000000000001"
	cancelled := true
	cases := []struct {
		name string
		f    dtask.Filter
		want bool
	}{
		{"empty", dtask.Filter{}, false},
		{"board and workspace scope only", dtask.Filter{BoardID: &board, WorkspaceID: "w"}, false},
		{"cancelled-archived board view", dtask.Filter{BoardID: &board, IncludeCancelledArchived: true}, false},
		{"approximate hint alone", dtask.Filter{BoardID: &board, ApproximateTotal: true}, false},
		{"state filter", dtask.Filter{StateKeys: []string{"backlog"}}, true},
		{"type filter", dtask.Filter{TypeKeys: []string{"bug"}}, true},
		{"assignee filter", dtask.Filter{AssigneeIDs: []string{"a"}}, true},
		{"unassigned", dtask.Filter{Unassigned: true}, true},
		{"search", dtask.Filter{Search: "auth"}, true},
		{"tag", dtask.Filter{Tags: []string{"go"}}, true},
		{"parent", dtask.Filter{ParentID: &board}, true},
		{"node", dtask.Filter{NodeID: &board}, true},
		{"node set", dtask.Filter{NodeIDs: []string{board}}, true},
		{"cancelled constraint", dtask.Filter{Cancelled: &cancelled}, true},
		{"creator", dtask.Filter{CreatorID: "a1"}, true},
		{"attributes", dtask.Filter{Attributes: []byte(`{"severity":"high"}`)}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasNarrowingTaskFilters(tc.f); got != tc.want {
				t.Errorf("hasNarrowingTaskFilters(%+v) = %v, want %v", tc.f, got, tc.want)
			}
		})
	}
}

func TestParseEstimatedRows(t *testing.T) {
	// Shape of EXPLAIN (FORMAT JSON): one top-level object whose Plan is the
	// root node; child nodes are nested under Plans and must be ignored.
	const plan = `[
          {
            "Plan": {
              "Node Type": "Index Scan",
              "Plan Rows": 12345,
              "Plans": [
                {"Node Type": "Seq Scan", "Plan Rows": 999999}
              ]
            },
            "Planning Time": 0.12,
            "Execution Time": 0.0
          }
        ]`
	got, err := parseEstimatedRows(plan)
	if err != nil {
		t.Fatalf("parseEstimatedRows: %v", err)
	}
	if got != 12345 {
		t.Errorf("rows = %d, want 12345 (the root node's estimate)", got)
	}

	if _, err := parseEstimatedRows(`[]`); err == nil {
		t.Error("empty plan must be an error")
	}
	if _, err := parseEstimatedRows(`not json`); err == nil {
		t.Error("malformed plan must be an error")
	}
}
