package automation

import (
	"encoding/json"
	"testing"
)

func sampleSnapshot() RoutingSnapshot {
	enabled := true
	return RoutingSnapshot{
		Routing: []AlertRoute{
			{Priorities: []string{"critical"}, Recipients: []string{"agent-1"}, Enabled: &enabled},
			{BoardID: "board-1", AssigneeIDs: []string{"user-1"}, Recipients: []string{"agent-2"}},
		},
		FallbackRecipients: []string{"fallback-1"},
	}
}

func TestRoutingSnapshotEqual(t *testing.T) {
	base := sampleSnapshot()
	clone := RoutingSnapshot{
		Routing:            append([]AlertRoute(nil), base.Routing...),
		FallbackRecipients: append([]string(nil), base.FallbackRecipients...),
	}
	if !base.Equal(clone) {
		t.Fatal("identical snapshots must be equal")
	}

	reordered := RoutingSnapshot{
		Routing:            []AlertRoute{base.Routing[1], base.Routing[0]},
		FallbackRecipients: base.FallbackRecipients,
	}
	if base.Equal(reordered) {
		t.Error("rule order must matter")
	}

	changed := clone
	changed.Routing = append([]AlertRoute(nil), clone.Routing...)
	changed.Routing[0].Recipients = []string{"agent-9"}
	if base.Equal(changed) {
		t.Error("recipient changes must matter")
	}

	changedFallback := clone
	changedFallback.FallbackRecipients = []string{"fallback-2"}
	if base.Equal(changedFallback) {
		t.Error("fallback changes must matter")
	}

	if (RoutingSnapshot{}).Equal(RoutingSnapshot{Routing: []AlertRoute{}}) {
		t.Error("nil and empty slices stay distinct, matching the previous JSON comparison")
	}
}

func BenchmarkRoutingSnapshotEqual(b *testing.B) {
	left, right := sampleSnapshot(), sampleSnapshot()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !left.Equal(right) {
			b.Fatal("unexpected inequality")
		}
	}
}

// Baseline kept for comparison: the previous JSON-marshal implementation.
func BenchmarkRoutingSnapshotEqualJSON(b *testing.B) {
	left, right := sampleSnapshot(), sampleSnapshot()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		l, _ := json.Marshal(left)
		r, _ := json.Marshal(right)
		if string(l) != string(r) {
			b.Fatal("unexpected inequality")
		}
	}
}
