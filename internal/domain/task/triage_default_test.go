package task

import (
	"reflect"
	"testing"
)

func TestApplyBoardTriageDefault(t *testing.T) {
	board := "b1"
	for _, tc := range []struct {
		name       string
		filter     Filter
		wantStates []string
		wantHidden bool
	}{
		{"board without a triage state", Filter{BoardID: &board}, BoardTriageStates(), true},
		{"board with an explicit state", Filter{BoardID: &board, TriageStates: []string{"accepted"}}, []string{"accepted"}, false},
		{"no board", Filter{WorkspaceID: "w1"}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.filter
			f.ApplyBoardTriageDefault()
			if !reflect.DeepEqual(f.TriageStates, tc.wantStates) {
				t.Errorf("TriageStates = %v, want %v", f.TriageStates, tc.wantStates)
			}
			if _, ok := f.HiddenPendingFilter(); ok != tc.wantHidden {
				t.Errorf("HiddenPendingFilter ok = %v, want %v", ok, tc.wantHidden)
			}
		})
	}
}

// The hidden count keeps the listing's other filters, but never counts
// archived cards.
func TestHiddenPendingFilterKeepsOtherFilters(t *testing.T) {
	board := "b1"
	f := Filter{BoardID: &board, Priorities: []string{"high"}, IncludeCancelledArchived: true}
	f.ApplyBoardTriageDefault()
	hidden, ok := f.HiddenPendingFilter()
	want := Filter{BoardID: &board, Priorities: []string{"high"}, TriageStates: []string{string(TriagePending)}}
	if !ok || !reflect.DeepEqual(hidden, want) {
		t.Errorf("hidden = %+v (%v), want %+v", hidden, ok, want)
	}
	if !reflect.DeepEqual(f.TriageStates, BoardTriageStates()) || !f.IncludeCancelledArchived {
		t.Errorf("listing filter was modified: %+v", f)
	}
}
