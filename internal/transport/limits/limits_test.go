package limits

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kanbanos/platform/internal/shared/dbwait"
)

func TestUnavailableReplacesOnlyErrorsAfterATimedOutWait(t *testing.T) {
	for _, tc := range []struct {
		name         string
		timedOut     bool
		status, want int
		body         string
	}{
		{"denied because the database was busy", true, http.StatusUnauthorized, http.StatusServiceUnavailable, "busy"},
		{"really denied", false, http.StatusUnauthorized, http.StatusUnauthorized, "from handler"},
		{"recovered from a timed out wait", true, http.StatusOK, http.StatusOK, "from handler"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			Unavailable("busy", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.timedOut {
					dbwait.Report(r.Context())
				}
				w.Header().Set("WWW-Authenticate", "Bearer")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, "from handler")
			})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			if rec.Code != tc.want || rec.Body.String() != tc.body {
				t.Errorf("got %d %q, want %d %q", rec.Code, rec.Body, tc.want, tc.body)
			}
			replaced := tc.want == http.StatusServiceUnavailable
			if got := rec.Header().Get("Retry-After") != ""; got != replaced {
				t.Errorf("Retry-After sent = %v, want %v", got, replaced)
			}
			if got := rec.Header().Get("WWW-Authenticate") == ""; got != replaced {
				t.Errorf("WWW-Authenticate removed = %v, want %v", got, replaced)
			}
		})
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("HTTP_READ_TIMEOUT", "45s")
	t.Setenv("HTTP_WRITE_TIMEOUT", "0")
	t.Setenv("HTTP_IDLE_TIMEOUT", "soon")
	got := FromEnv(slog.New(slog.NewTextHandler(io.Discard, nil)))
	want := Config{ReadHeader: 10 * time.Second, Read: 45 * time.Second, Idle: 2 * time.Minute, Transfer: 15 * time.Minute}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
