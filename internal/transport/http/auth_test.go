package http

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The policy engine trusts a context without identity as the system actor, so
// no administration route may reach a service unauthenticated. The server has
// no services here: a request that got past requireAuth would panic into 500.
func TestAdministrationRoutesRejectMissingIdentity(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := NewServer(Config{AuthSecret: "test"}, ServerDeps{Logger: logger}).Handler()
	for _, route := range [][2]string{
		{"GET", "/tenants"}, {"POST", "/tenants"}, {"GET", "/tenants/x"}, {"PUT", "/tenants/x"},
		{"GET", "/workspaces"}, {"POST", "/workspaces"},
		{"GET", "/identities"}, {"POST", "/identities"}, {"GET", "/identities/x"}, {"PUT", "/identities/x"},
		{"GET", "/identities/x/credentials"}, {"POST", "/identities/x/credentials"}, {"DELETE", "/credentials/x"},
		{"GET", "/memberships"}, {"POST", "/memberships"}, {"DELETE", "/memberships/x"},
		{"POST", "/agents"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(route[0], "/api/v1"+route[1], nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a token: status %d, want 401", route[0], route[1], rec.Code)
		}
	}
}
