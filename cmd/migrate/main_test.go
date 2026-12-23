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

func TestResolveDirection(t *testing.T) {
	cases := []struct {
		name    string
		flag    string
		args    []string
		want    string
		wantErr bool
	}{
		{name: "flag default", flag: "up", args: nil, want: "up"},
		{name: "explicit up", flag: "down", args: []string{"up"}, want: "up"},
		{name: "explicit down overrides flag", flag: "up", args: []string{"down"}, want: "down"},
		{name: "unknown positional", flag: "up", args: []string{"sideways"}, wantErr: true},
		{name: "unknown flag value", flag: "sideways", args: nil, wantErr: true},
		{name: "status flag", flag: "status", args: nil, want: "status"},
		{name: "status positional", flag: "up", args: []string{"status"}, want: "status"},
		{name: "extra args", flag: "up", args: []string{"up", "down"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveDirection(tc.flag, tc.args)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("want an error, got direction %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("direction = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAddMigrationRejectsDuplicates(t *testing.T) {
	byVersion := map[int64]*migration{}
	if err := addMigration(byVersion, 7, "up", "up-a"); err != nil {
		t.Fatalf("first up: %v", err)
	}
	if err := addMigration(byVersion, 7, "down", "down-a"); err != nil {
		t.Fatalf("matching down: %v", err)
	}
	if err := addMigration(byVersion, 7, "up", "up-b"); err == nil {
		t.Fatal("want an error for a duplicate up migration")
	}
	if err := addMigration(byVersion, 7, "down", "down-b"); err == nil {
		t.Fatal("want an error for a duplicate down migration")
	}
	if err := addMigration(byVersion, 8, "up", "up-c"); err != nil {
		t.Fatalf("new version: %v", err)
	}
	if byVersion[7].up != "up-a" || byVersion[7].down != "down-a" {
		t.Fatal("duplicate files must not overwrite the first pair")
	}
}
