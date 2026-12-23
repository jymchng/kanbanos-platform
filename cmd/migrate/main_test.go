package main

import (
	"reflect"
	"testing"
)

func TestPendingVersions(t *testing.T) {
	versions := []int64{1, 2, 3, 5}
	cases := []struct {
		name    string
		applied map[int64]bool
		want    []int64
	}{
		{"none applied", map[int64]bool{}, []int64{1, 2, 3, 5}},
		{"all applied", map[int64]bool{1: true, 2: true, 3: true, 5: true}, []int64{}},
		{"gaps", map[int64]bool{2: true}, []int64{1, 3, 5}},
		{"applied version not in files is ignored", map[int64]bool{4: true}, []int64{1, 2, 3, 5}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := pendingVersions(versions, tc.applied); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("pendingVersions = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLastApplied(t *testing.T) {
	versions := []int64{1, 2, 3}
	if last, ok := lastApplied(versions, map[int64]bool{1: true, 3: true}); !ok || last != 3 {
		t.Errorf("lastApplied = %d, %v; want 3, true", last, ok)
	}
	if last, ok := lastApplied(versions, map[int64]bool{}); ok || last != 0 {
		t.Errorf("lastApplied empty = %d, %v; want 0, false", last, ok)
	}
	// A version applied outside this directory does not become the next revert.
	if _, ok := lastApplied(versions, map[int64]bool{9: true}); ok {
		t.Error("lastApplied must ignore versions not present in the directory")
	}
}
