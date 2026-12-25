package http

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func TestInternalErrorsStayOnTheServer(t *testing.T) {
	database := errors.New(`relation "tasks" does not exist`)
	for name, tc := range map[string]struct {
		err    error
		status int
		body   string
		logged bool
	}{
		"classified":        {apperrors.Internal("list tasks: %v", database), 500, `"message":"internal server error"`, true},
		"not classified":    {database, 500, `"message":"internal server error"`, true},
		"a plain statement": {apperrors.Internal("attachment storage is not configured"), 500, "attachment storage is not configured", true},
		"a client error":    {apperrors.NotFound("task not found"), 404, "task not found", false},
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			handler := requestIDMiddleware(loggingMiddleware(slog.New(slog.NewTextHandler(&logs, nil)),
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeError(w, tc.err) })))
			req := httptest.NewRequest(http.MethodGet, "/tasks", nil)
			req.Header.Set("X-Request-ID", "req-42")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if body := rec.Body.String(); rec.Code != tc.status || !strings.Contains(body, tc.body) || strings.Contains(body, "relation") {
				t.Errorf("answer = %d %s", rec.Code, body)
			}
			failure := ""
			for line := range strings.Lines(logs.String()) {
				if strings.Contains(line, "level=ERROR") {
					failure = line
				}
			}
			if (failure != "") != tc.logged {
				t.Errorf("logs = %s", logs.String())
			}
			if tc.logged && !strings.Contains(failure, "request_id=req-42") {
				t.Errorf("the error is logged without the request id: %s", failure)
			}
			if strings.HasPrefix(name, "classified") && !strings.Contains(failure, "list tasks") {
				t.Errorf("the log lost the cause: %s", failure)
			}
		})
	}
}
