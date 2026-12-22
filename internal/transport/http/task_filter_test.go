package http

import (
	"net/http/httptest"
	"testing"
)

// TestTaskFilterFromQueryApproximateCount locks in when a listing may skip the
// exact COUNT(*): board views by default, with count=exact as the opt-out.
// Narrowing filters still leave the final decision to the repository.
func TestTaskFilterFromQueryApproximateCount(t *testing.T) {
	cases := []struct {
		name string
		url  string
		want bool
	}{
		{"board view", "/api/v1/tasks?board_id=e0000000-0000-4000-8000-000000000001", true},
		{"board view with a narrowing filter", "/api/v1/tasks?board_id=e0000000-0000-4000-8000-000000000001&state=backlog", true},
		{"explicit exact count", "/api/v1/tasks?board_id=e0000000-0000-4000-8000-000000000001&count=exact", false},
		{"workspace listing stays exact", "/api/v1/tasks?workspace_id=b0000000-0000-4000-8000-000000000001", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := taskFilterFromQuery(httptest.NewRequest("GET", tc.url, nil))
			if err != nil {
				t.Fatalf("taskFilterFromQuery: %v", err)
			}
			if f.ApproximateTotal != tc.want {
				t.Errorf("ApproximateTotal = %v, want %v", f.ApproximateTotal, tc.want)
			}
		})
	}
}
