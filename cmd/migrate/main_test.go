package main

import "testing"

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
		{name: "unknown", flag: "up", args: []string{"sideways"}, wantErr: true},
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
