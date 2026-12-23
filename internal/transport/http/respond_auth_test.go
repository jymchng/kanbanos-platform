package http

import (
	"net/http"
	"net/http/httptest"
	"testing"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func TestWriteErrorChallengesUnauthorized(t *testing.T) {
	rec := httptest.NewRecorder()
	writeError(rec, apperrors.Unauthorized("authentication required"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); got != `Bearer realm="kanbanos"` {
		t.Errorf("WWW-Authenticate = %q", got)
	}

	rec = httptest.NewRecorder()
	writeError(rec, apperrors.Forbidden("nope"))
	if got := rec.Header().Get("WWW-Authenticate"); got != "" {
		t.Errorf("forbidden response has a challenge: %q", got)
	}
}
