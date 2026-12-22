package pprof_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/authx"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
	"github.com/kanbanos/platform/internal/transport/pprof"
)

type authorizeCall struct {
	action, resourceType, tenantID string
}

type fakeEnforcer struct {
	mu    sync.Mutex
	allow bool
	calls []authorizeCall
}

func (f *fakeEnforcer) Authorize(_ context.Context, action, resourceType string, res dpolicy.Resource) dpolicy.Decision {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, authorizeCall{action, resourceType, res.TenantID})
	return dpolicy.Decision{Allowed: f.allow}
}

func (f *fakeEnforcer) recorded() []authorizeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]authorizeCall(nil), f.calls...)
}

func token(t *testing.T, sub, tenant string) string {
	t.Helper()
	return tokenWith(t, map[string]any{
		authx.ClaimSub: sub, authx.ClaimTenant: tenant, authx.ClaimType: "human",
	})
}

func tokenWith(t *testing.T, claims map[string]any) string {
	t.Helper()
	tok, err := authx.IssueToken([]byte("test-secret"), claims, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestPprofRequiresAdminAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name       string
		authorize  bool
		token      string
		want       int
		wantChecks int
	}{
		{name: "no token", want: http.StatusUnauthorized},
		{name: "invalid token", token: "not-a-token", want: http.StatusUnauthorized},
		{name: "member denied", token: token(t, "member", "t1"), want: http.StatusForbidden, wantChecks: 1},
		{name: "tenant admin allowed", authorize: true, token: token(t, "admin", "t1"), want: http.StatusOK, wantChecks: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enforcer := &fakeEnforcer{allow: tc.authorize}
			h := pprof.Handler(pprof.Config{AuthSecret: "test-secret", Enforcer: enforcer})
			req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
			calls := enforcer.recorded()
			if len(calls) != tc.wantChecks {
				t.Fatalf("authorization checks = %d, want %d", len(calls), tc.wantChecks)
			}
			if len(calls) == 1 {
				got := calls[0]
				if got.action != dpolicy.ActionConfigure || got.resourceType != "debug" || got.tenantID != "t1" {
					t.Errorf("authorized %+v, want configure on debug in tenant t1", got)
				}
			}
			if tc.want == http.StatusOK && rec.Body.Len() == 0 {
				t.Error("the profiling index should render a body")
			}
		})
	}
}

// A token whose credential was revoked is rejected before authorization.
func TestPprofRejectsRevokedCredential(t *testing.T) {
	enforcer := &fakeEnforcer{allow: true}
	h := pprof.Handler(pprof.Config{
		AuthSecret: "test-secret", Enforcer: enforcer, Credentials: revokedCredential{},
	})
	tok := tokenWith(t, map[string]any{
		authx.ClaimSub: "admin", authx.ClaimTenant: "t1", authx.ClaimType: "human",
		authx.ClaimCred: "cred-1",
	})
	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if calls := enforcer.recorded(); len(calls) != 0 {
		t.Errorf("authorization ran %d times for a revoked credential", len(calls))
	}
}

type revokedCredential struct{}

func (revokedCredential) CheckCredentialActive(context.Context, string) error {
	return errors.New("credential revoked")
}

// The public API mux must never expose the profiling endpoints.
func TestAPIHandlerHasNoPprofRoutes(t *testing.T) {
	h := httpserver.NewServer(httpserver.Config{AuthSecret: "test-secret"}, httpserver.ServerDeps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}).Handler()
	tok := token(t, "admin", "t1")
	for _, path := range []string{"/debug/pprof/", "/api/v1/debug/pprof/", "/debug/pprof/goroutine"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", path, rec.Code)
		}
	}
}
