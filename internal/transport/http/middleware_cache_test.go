package http

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNoStoreMiddlewarePreservesExplicitPolicies(t *testing.T) {
	cases := []struct {
		name   string
		policy string
		want   string
	}{
		{"default", "", "no-store"},
		{"conditional snapshot", "no-cache", "no-cache"},
		{"immutable attachment", "private, max-age=31536000, immutable", "private, max-age=31536000, immutable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := noStoreMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.policy != "" {
					w.Header().Set("Cache-Control", tc.policy)
				}
				w.WriteHeader(http.StatusOK)
			}))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil))
			if got := rec.Header().Get("Cache-Control"); got != tc.want {
				t.Errorf("Cache-Control = %q, want %q", got, tc.want)
			}
		})
	}
}
