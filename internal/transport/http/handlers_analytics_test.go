package http

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appanalytics "github.com/kanbanos/platform/internal/application/analytics"
	danalytics "github.com/kanbanos/platform/internal/domain/analytics"
	"github.com/kanbanos/platform/internal/shared/authx"
)

type analyticsRepo struct {
	changes []appanalytics.StateChange
	cards   []danalytics.CardTiming
}

func (r *analyticsRepo) StateChanges(context.Context, string, time.Time) ([]appanalytics.StateChange, error) {
	return r.changes, nil
}

func (r *analyticsRepo) Completions(context.Context, string, time.Time, time.Time) ([]danalytics.CardTiming, error) {
	return r.cards, nil
}

func TestParseDateParam(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		end  bool
		want string
	}{
		{"", false, "0001-01-01T00:00:00Z"},
		{"2026-02-03", false, "2026-02-03T00:00:00Z"},
		{"2026-02-03", true, "2026-02-03T23:59:59.999999999Z"},
		{"2026-02-03T04:05:06Z", false, "2026-02-03T04:05:06Z"},
	} {
		got, err := parseDateParam(tc.raw, tc.end)
		if err != nil {
			t.Fatalf("parseDateParam(%q): %v", tc.raw, err)
		}
		if got.Format(time.RFC3339Nano) != tc.want {
			t.Errorf("parseDateParam(%q) = %s, want %s", tc.raw, got.Format(time.RFC3339Nano), tc.want)
		}
	}
	if _, err := parseDateParam("yesterday", false); err == nil {
		t.Error("a non-date must be rejected")
	}
}

func TestAnalyticsEndpointReturnsTenantReport(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	done := at.Add(time.Hour)
	repo := &analyticsRepo{
		changes: []appanalytics.StateChange{{Day: at, To: "backlog", Cards: 1}, {Day: at, From: "backlog", To: "done", Cards: 1}},
		cards:   []danalytics.CardTiming{{TaskID: "t1", Number: 1, Title: "Task", CreatedAt: at, CompletedAt: &done}},
	}
	h := NewServer(Config{AuthSecret: "test"}, ServerDeps{
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Analytics: appanalytics.NewService(repo, allowAll{}),
	}).Handler()

	token, err := authx.IssueToken([]byte("test"), map[string]any{
		authx.ClaimSub: "u1", authx.ClaimTenant: "t1", authx.ClaimType: "human",
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/analytics?from=2026-01-01&to=2026-01-03", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); !strings.Contains(body, `"completed":1`) || !strings.Contains(body, `"flow"`) {
		t.Errorf("body = %s, want a completed card and flow points", body)
	}
}
