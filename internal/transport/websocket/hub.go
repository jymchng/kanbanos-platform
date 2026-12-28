// Package websocket implements real-time collaboration (PRD 21): a
// subscription hub that streams the event log and in-app notifications to
// connected clients, with replay after a reconnect and presence.
package websocket

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/dbwait"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

const (
	writeWait  = 10 * time.Second
	pongWait   = 60 * time.Second
	pingPeriod = (pongWait * 9) / 10
	// credentialCheckPeriod bounds how long a revoked credential keeps its
	// connection (plus one queryTimeout).
	credentialCheckPeriod = 30 * time.Second
	// pollFallback bounds the delay of an event whose wake-up was lost.
	pollFallback = 5 * time.Second
	queryTimeout = 10 * time.Second
	// closeGrace is how long a closing connection may take to accept what is
	// already being written and the close frame.
	closeGrace = time.Second

	readLimit        = 32 << 10
	sendQueueSize    = 1024
	maxSubscriptions = 256
)

// Source is the persisted event log and inbox the hub tails (implemented by
// the PostgreSQL store). Its methods only read.
type Source interface {
	// EventHead returns the highest committed sequence number and the recent
	// numbers below it that are not visible: rolled back, or still in flight.
	EventHead(ctx context.Context) (head int64, missing []int64, err error)
	// EventsAfter returns, in sequence order, up to limit events of all
	// tenants above seq, plus those of missing that have become visible.
	EventsAfter(ctx context.Context, seq int64, missing []int64, limit int) ([]devent.Event, error)
	// ReplaySince returns up to limit events of one tenant above sinceSeq.
	ReplaySince(ctx context.Context, tenantID string, sinceSeq int64, limit int) ([]devent.Event, error)
	// NotificationsFor returns, oldest first, up to limit notifications of
	// the recipients created at or after since, without those in exclude.
	NotificationsFor(ctx context.Context, recipients []dnotification.Recipient, since time.Time, exclude []string, limit int) ([]dnotification.Notification, error)

	// The rest is asked only for tenants that limit reading.

	// EventPlaces returns, by sequence number, where the events' records are.
	EventPlaces(ctx context.Context, tenantID string, seqs []int64) (map[int64]dpolicy.EventPlace, error)
	// ReadableNotifications returns those of the ids that are about something
	// in the scope.
	ReadableNotifications(ctx context.Context, tenantID string, scope dpolicy.ReadScope, ids []string) ([]string, error)
}

// Authenticator verifies that a token's credential is still valid.
type Authenticator interface {
	CheckCredentialActive(ctx context.Context, credentialID string) error
}

// Hub maintains connections and fan-out.
type Hub struct {
	logger     *slog.Logger
	secret     string
	identities Authenticator
	source     Source

	credentialCheck time.Duration
	poll            time.Duration

	scoping

	// started wakes Run when a connection arrives.
	started chan struct{}
	// startMu serializes startTail.
	startMu sync.Mutex

	mu      sync.Mutex
	clients map[string]map[*client]struct{} // by tenant
	open    int                             // connections, including those still in the handshake
	closed  bool
	// tail is nil while nobody is connected. Only Run uses its content.
	tail *tail
	// handlers counts the open connections for Shutdown.
	handlers sync.WaitGroup
}

// NewHub creates a hub. Run must be running for anything to be delivered.
// Without a limiter no tenant limits reading.
func NewHub(logger *slog.Logger, secret string, identities Authenticator, source Source, limiter Limiter) *Hub {
	return &Hub{
		logger: logger, secret: secret, identities: identities, source: source,
		credentialCheck: credentialCheckPeriod, poll: pollFallback,
		scoping: scoping{limiter: limiter, scopeAge: maxScopeAge, scopeSlots: make(chan struct{}, scopeLoads)},
		started: make(chan struct{}, 1),
		clients: make(map[string]map[*client]struct{}),
	}
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	// CORS is handled by the HTTP middleware; allow any origin here because
	// the token itself authenticates the session.
	CheckOrigin: func(r *http.Request) bool { return true },
}

// HandleWS upgrades and serves a websocket connection. The token is passed
// via the "token" query parameter because browsers cannot set headers on
// websocket upgrades; the caller identity always comes from the verified
// token, never from client-supplied fields (PRD 19.4).
func (h *Hub) HandleWS(w http.ResponseWriter, r *http.Request) {
	session, err := h.authenticate(r)
	if err != nil {
		if apperrors.CodeOf(err) == apperrors.CodeInternal {
			h.logger.Error("websocket authentication failed", "request_id", appctx.RequestIDFrom(r.Context()), "error", err)
		}
		writeWSError(w, http.StatusUnauthorized, err)
		return
	}
	if !h.acquire() {
		writeWSError(w, http.StatusServiceUnavailable, apperrors.Internal("server is shutting down"))
		return
	}
	defer h.release()
	// The tail must be positioned before the client is told it is connected,
	// or an event committed right after that would be skipped.
	if err := h.startTail(r.Context()); err != nil {
		h.logger.Error("websocket event tail could not start", "error", err)
		writeWSError(w, http.StatusServiceUnavailable, apperrors.Internal("live updates are unavailable"))
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // the upgrader has answered
	}
	ctx, cancel := context.WithCancel(r.Context())
	c := newClient(conn, session, cancel)
	var workers sync.WaitGroup
	workers.Go(func() { c.writeLoop(ctx) })
	workers.Go(func() { h.watchCredential(ctx, c) })
	if h.limiter != nil {
		workers.Go(func() { h.limitLoop(ctx, c) })
	}
	h.register(c)
	h.readLoop(ctx, c)
	h.unregister(c)
	c.close(websocket.CloseNormalClosure, "")
	workers.Wait()
}

func (h *Hub) authenticate(r *http.Request) (session, error) {
	var s session
	token := r.URL.Query().Get("token")
	if token == "" {
		return s, apperrors.Unauthorized("missing token")
	}
	claims, err := authx.ParseToken([]byte(h.secret), token)
	if err != nil {
		return s, err
	}
	if s.identityID, err = authx.StringClaim(claims, authx.ClaimSub); err != nil {
		return s, err
	}
	if s.tenantID, err = authx.StringClaim(claims, authx.ClaimTenant); err != nil {
		return s, err
	}
	s.credentialID, _ = claims[authx.ClaimCred].(string)
	if exp, ok := claims[authx.ClaimExpiry].(float64); ok {
		s.expiresAt = time.Unix(int64(exp), 0)
	}
	return s, h.checkCredential(r.Context(), s)
}

func (h *Hub) checkCredential(ctx context.Context, s session) error {
	if s.credentialID == "" || h.identities == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	return h.identities.CheckCredentialActive(ctx, s.credentialID)
}

// watchCredential closes the connection once its token expires or its
// credential is no longer active.
func (h *Hub) watchCredential(ctx context.Context, c *client) {
	var expired <-chan time.Time
	if !c.expiresAt.IsZero() {
		timer := time.NewTimer(time.Until(c.expiresAt))
		defer timer.Stop()
		expired = timer.C
	}
	check := time.NewTicker(h.credentialCheck)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-expired:
			c.close(websocket.ClosePolicyViolation, "token expired")
			return
		case <-check.C:
			checkCtx, wait := dbwait.Watch(ctx)
			if err := h.checkCredential(checkCtx, c.session); err != nil {
				if wait.TimedOut() {
					continue // the database was busy, which says nothing about the credential
				}
				c.close(websocket.ClosePolicyViolation, "credential is no longer valid")
				return
			}
		}
	}
}

// acquire counts a connection. It reports false once the hub is shut down.
func (h *Hub) acquire() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.open++
	h.handlers.Add(1)
	return true
}

func (h *Hub) release() {
	h.mu.Lock()
	h.open--
	h.mu.Unlock()
	h.handlers.Done()
}

func (h *Hub) register(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		c.close(websocket.CloseGoingAway, "server is shutting down")
		return
	}
	if h.clients[c.tenantID] == nil {
		h.clients[c.tenantID] = make(map[*client]struct{})
	}
	h.clients[c.tenantID][c] = struct{}{}
}

func (h *Hub) unregister(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients[c.tenantID], c)
	if len(h.clients[c.tenantID]) == 0 {
		delete(h.clients, c.tenantID)
	}
}

// tenantClients returns a tenant's connected clients.
func (h *Hub) tenantClients(tenantID string) []*client {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*client, 0, len(h.clients[tenantID]))
	for c := range h.clients[tenantID] {
		out = append(out, c)
	}
	return out
}

// Shutdown refuses new connections, closes the open ones and waits until
// their handlers have returned or ctx is done. http.Server.Shutdown does not
// do this: it ignores hijacked connections.
func (h *Hub) Shutdown(ctx context.Context) error {
	h.mu.Lock()
	h.closed = true
	for _, clients := range h.clients {
		for c := range clients {
			c.close(websocket.CloseGoingAway, "server is shutting down")
		}
	}
	h.mu.Unlock()
	done := make(chan struct{})
	go func() {
		h.handlers.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Presence returns the identities of one tenant that have at least one open
// connection (PRD 21 presence).
func (h *Hub) Presence(tenantID string) []string {
	seen := make(map[string]bool)
	out := []string{}
	for _, c := range h.tenantClients(tenantID) {
		if !seen[c.identityID] {
			seen[c.identityID] = true
			out = append(out, c.identityID)
		}
	}
	return out
}

func writeWSError(w http.ResponseWriter, status int, err error) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": apperrors.PublicMessage(err)})
}
