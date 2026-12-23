package http

import (
	"net/http"
	"net/http/httptest"
	"testing"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func TestWriteErrorRetryAfter(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		want   string
		status int
	}{
		{"seconds", apperrors.RateLimited("slow down").WithDetail("retry_after_seconds", 42), "42", http.StatusTooManyRequests},
		{"millis round up", apperrors.RateLimited("slow down").WithDetail("retry_after_ms", 1500), "2", http.StatusTooManyRequests},
		{"string hint", apperrors.RateLimited("slow down").WithDetail("retry_after_seconds", "7"), "7", http.StatusTooManyRequests},
		{"no hint", apperrors.RateLimited("slow down"), "", http.StatusTooManyRequests},
		{"zero hint", apperrors.RateLimited("slow down").WithDetail("retry_after_seconds", 0), "", http.StatusTooManyRequests},
		{"non rate limit error", apperrors.Validation("bad").WithDetail("retry_after_seconds", 9), "", http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeError(rec, tc.err)
			if rec.Code != tc.status {
				t.Errorf("status = %d, want %d", rec.Code, tc.status)
			}
			if got := rec.Header().Get("Retry-After"); got != tc.want {
				t.Errorf("Retry-After = %q, want %q", got, tc.want)
			}
		})
	}
}
