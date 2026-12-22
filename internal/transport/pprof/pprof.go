// Package pprof serves Go's profiling endpoints on a dedicated debug
// listener. Every request is bearer-authenticated and authorized as tenant
// administration, and the handler must never be mounted on the public API
// mux: profiling dumps expose process memory and goroutine state.
package pprof

import (
	"context"
	"net/http"
	httppprof "net/http/pprof"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
)

// Config carries the authentication secret and the authorization boundary.
type Config struct {
	AuthSecret string
	Enforcer   apppolicy.Enforcer
	// Credentials, when set, rejects tokens whose credential was revoked or
	// expired, as the API auth middleware does.
	Credentials CredentialChecker
}

// CredentialChecker verifies that a token's credential is still usable.
type CredentialChecker interface {
	CheckCredentialActive(ctx context.Context, credentialID string) error
}

// Handler returns the profiling endpoints behind authentication and a
// tenant-administration check.
func Handler(cfg Config) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", httppprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", httppprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", httppprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", httppprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", httppprof.Trace)
	return requireAdmin(cfg, mux)
}

// requireAdmin authenticates the bearer token and requires a tenant-scoped
// role that grants the configure action. Workspace, node or board roles do
// not count: the debug listener is tenant administration.
func requireAdmin(cfg Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, err := authx.BearerToken(r.Header.Get("Authorization"))
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		claims, err := authx.ParseToken([]byte(cfg.AuthSecret), token)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		sub, err := authx.StringClaim(claims, authx.ClaimSub)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		tenantID, err := authx.StringClaim(claims, authx.ClaimTenant)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if credID, _ := claims[authx.ClaimCred].(string); credID != "" && cfg.Credentials != nil {
			if err := cfg.Credentials.CheckCredentialActive(r.Context(), credID); err != nil {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		typ, _ := claims[authx.ClaimType].(string)
		idn := appctx.IdentityContext{ID: sub, TenantID: tenantID, Type: appctx.ActorType(typ)}
		if idn.Type == "" {
			idn.Type = appctx.ActorHuman
		}
		ctx := apppolicy.WithRequestMemo(appctx.WithIdentity(r.Context(), idn))
		if err := apppolicy.RequireTenant(ctx, cfg.Enforcer, dpolicy.ActionConfigure, "debug", tenantID); err != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
