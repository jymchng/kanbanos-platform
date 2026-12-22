package http

import (
	"bufio"
	"log/slog"
	"net"
	"net/http"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
)

// statusRecorder captures the response status for logging.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap keeps the underlying writer reachable for http.ResponseController.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Flush forwards flushes, through any inner wrappers, so streaming handlers
// (SSE) that assert http.Flusher work through the logging wrapper.
func (r *statusRecorder) Flush() {
	_ = http.NewResponseController(r.ResponseWriter).Flush()
}

// Hijack hands over the connection for WebSocket upgrades: gorilla/websocket
// asserts http.Hijacker and does not use Unwrap.
func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(r.ResponseWriter).Hijack()
	if err == nil {
		r.status = http.StatusSwitchingProtocols
	}
	return conn, rw, err
}

// recoverMiddleware converts panics into 500 responses (graceful errors).
func recoverMiddleware(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("panic recovered", "panic", rec, "path", r.URL.Path)
				writeError(w, apperrors.Internal("internal server error"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// requestIDMiddleware assigns a correlation ID to every request.
func requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := r.Header.Get("X-Request-ID")
		if requestID == "" {
			requestID = appid.NewID()
		}
		w.Header().Set("X-Request-ID", requestID)
		next.ServeHTTP(w, r.WithContext(appctx.WithRequestID(r.Context(), requestID)))
	})
}

// loggingMiddleware logs each request with duration and status.
func loggingMiddleware(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		next.ServeHTTP(rec, r)
		logger.Info("http_request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"request_id", appctx.RequestIDFrom(r.Context()),
		)
	})
}

// corsMiddleware permits the web frontend origins.
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-ID, X-Workspace-ID, Idempotency-Key")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// authMiddleware authenticates bearer tokens and installs the identity in
// the request context. The caller identity always comes from the
// authenticated session, never from tool arguments (PRD 19.4).
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		if header == "" {
			// Public endpoints pass through unauthenticated.
			next.ServeHTTP(w, r)
			return
		}
		token, err := authx.BearerToken(header)
		if err != nil {
			writeError(w, err)
			return
		}
		claims, err := authx.ParseToken([]byte(s.config.AuthSecret), token)
		if err != nil {
			writeError(w, err)
			return
		}
		sub, err := authx.StringClaim(claims, authx.ClaimSub)
		if err != nil {
			writeError(w, err)
			return
		}
		tenantID, err := authx.StringClaim(claims, authx.ClaimTenant)
		if err != nil {
			writeError(w, err)
			return
		}
		typ, _ := claims[authx.ClaimType].(string)
		credID, _ := claims[authx.ClaimCred].(string)
		if credID != "" {
			if err := s.identities.CheckCredentialActive(r.Context(), credID); err != nil {
				writeError(w, err)
				return
			}
		}
		idn := appctx.IdentityContext{
			ID:       sub,
			TenantID: tenantID,
			Type:     appctx.ActorType(typ),
		}
		if idn.Type == "" {
			idn.Type = appctx.ActorHuman
		}
		ctx := apppolicy.WithRequestMemo(appctx.WithIdentity(r.Context(), idn))
		if wsID := r.Header.Get("X-Workspace-ID"); wsID != "" {
			ctx = appctx.WithWorkspaceID(ctx, wsID)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// requireAuth rejects unauthenticated requests (protected route helper).
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := appctx.IdentityFrom(r.Context()); !ok {
			writeError(w, apperrors.Unauthorized("authentication required"))
			return
		}
		next.ServeHTTP(w, r)
	})
}
