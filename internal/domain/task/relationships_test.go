package task

import "testing"

func TestRelationshipLabels(t *testing.T) {
	cases := []struct {
		key, forward, inverse string
	}{
		{RelDuplicates, "duplicates", "duplicated by"},
		{RelRelated, "relates to", "relates to"},
		{RelClones, "clones", "cloned from"},
		{RelCausedBy, "caused by", "causes"},
		{RelBlocks, "blocks", "blocked by"},
		{"custom", "custom", "custom"},
	}
	for _, tc := range cases {
		f, i := RelationshipLabels(tc.key)
		if f != tc.forward || i != tc.inverse {
			t.Errorf("RelationshipLabels(%q) = %q/%q, want %q/%q", tc.key, f, i, tc.forward, tc.inverse)
		}
	}
}

func TestRelationshipCyclePolicy(t *testing.T) {
	for _, key := range []string{RelParentChild, RelBlocks, RelDependsOn, RelDuplicates, RelClones, RelCausedBy} {
		if !RelationshipRejectsCycle(key) {
			t.Errorf("%s must reject cycles", key)
		}
	}
	for _, key := range []string{RelRelated, RelReferences} {
		if RelationshipRejectsCycle(key) {
			t.Errorf("%s must allow cycles", key)
		}
	}
	if !RelationshipSymmetric(RelRelated) || RelationshipSymmetric(RelDuplicates) {
		t.Error("only relates_to is symmetric")
	}
}
