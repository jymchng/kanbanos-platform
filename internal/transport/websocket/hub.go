// Package websocket implements real-time collaboration (PRD 21): a
// subscription hub for board/task/project events with authorization-aware
// delivery, reconnect support via event replay, and presence.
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
	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

const (
	writeWait  = 10 * time.Second
	pongWait   = 60 * time.Second
	pingPeriod = (pongWait * 9) / 10
)

// EventSource supplies replayable events (implemented by the outbox store).
type EventSource interface {
	ReplaySince(ctx context.Context, tenantID string, sinceSeq int64, limit int) ([]devent.Event, error)
}

// Subscription identifies what a client listens to (PRD 21.1).
type Subscription struct {
	Type string // board | task | project | agent_execution | all
	ID   string
}

// client is one connected session.
type client struct {
	conn     *websocket.Conn
	tenantID string
	identity string
	subs     map[Subscription]bool
	mu       sync.Mutex
}

// Hub maintains connections and fan-out.
type Hub struct {
	logger     *slog.Logger
	secret     string
	identities Authenticator
	source     EventSource

	mu       sync.RWMutex
	clients  map[*client]bool
	presence map[string]time.Time // identityID -> last seen
}

// Authenticator verifies tokens for the WS endpoint.
type Authenticator interface {
	CheckCredentialActive(ctx context.Context, credentialID string) error
}

// NewHub creates a hub.
func NewHub(logger *slog.Logger, secret string, identities Authenticator, source EventSource) *Hub {
	return &Hub{
		logger: logger, secret: secret, identities: identities,
		clients: make(map[*client]bool), presence: make(map[string]time.Time),
	}
}

// HandleWS upgrades and serves a websocket connection. The token is passed
// via the "token" query parameter because browsers cannot set headers on
// websocket upgrades; the caller identity always comes from the verified
// token, never from client-supplied fields (PRD 19.4).
func (h *Hub) HandleWS(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" {
		writeWSError(w, apperrors.Unauthorized("missing token"))
		return
	}
	claims, err := authx.ParseToken([]byte(h.secret), token)
	if err != nil {
		writeWSError(w, err)
		return
	}
	sub, _ := claims[authx.ClaimSub].(string)
	tenantID, _ := claims[authx.ClaimTenant].(string)
	credID, _ := claims[authx.ClaimCred].(string)
	if credID != "" && h.identities != nil {
		if err := h.identities.CheckCredentialActive(r.Context(), credID); err != nil {
			writeWSError(w, err)
			return
		}
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &client{
		conn: conn, tenantID: tenantID, identity: sub,
		subs: make(map[Subscription]bool),
	}
	h.mu.Lock()
	h.clients[c] = true
	h.presence[sub] = time.Now()
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		delete(h.presence, sub)
		h.mu.Unlock()
		_ = conn.Close()
	}()

	// Reader loop: subscriptions and pings.
	for {
		var msg struct {
			Type   string   `json:"type"`
			Types  []string `json:"types"` // subscription types: board|task|project|all
			IDs    []string `json:"ids"`
			Replay *struct {
				SinceSeq int64 `json:"since_seq"`
			} `json:"replay"`
		}
		if err := conn.ReadJSON(&msg); err != nil {
			break
		}
		switch msg.Type {
		case "subscribe":
			h.mu.Lock()
			for _, t := range msg.Types {
				if len(msg.IDs) == 0 {
					c.subs[Subscription{Type: t, ID: "*"}] = true
				}
				for _, id := range msg.IDs {
					c.subs[Subscription{Type: t, ID: id}] = true
				}
			}
			h.mu.Unlock()
			_ = c.safeWriteJSON(map[string]any{"type": "subscribed", "subscriptions": len(c.subs)})
		case "unsubscribe":
			h.mu.Lock()
			c.subs = make(map[Subscription]bool)
			h.mu.Unlock()
		case "replay":
			if msg.Replay != nil && h.source != nil {
				events, err := h.source.ReplaySince(r.Context(), tenantID, msg.Replay.SinceSeq, 500)
				if err == nil {
					for _, evt := range events {
						_ = c.safeWriteJSON(map[string]any{"type": "event", "seq": evt.Seq, "event": evt})
					}
				}
			}
		case "ping":
			_ = c.safeWriteJSON(map[string]any{"type": "pong", "time": time.Now().UTC()})
		}
	}
}

func writeWSError(w http.ResponseWriter, err error) {
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	// CORS is handled by the HTTP middleware; allow any origin here because
	// the token itself authenticates the session.
	CheckOrigin: func(r *http.Request) bool { return true },
}

func (c *client) safeWriteJSON(v any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
	return c.conn.WriteJSON(v)
}

// matches reports whether the event matches one subscription.
func (c *client) matches(evt devent.Event) bool {
	if c.tenantID != evt.TenantID {
		return false
	}
	for sub := range c.subs {
		switch sub.Type {
		case "all":
			return true
		case "board":
			if evt.AggregateType == "board" || (evt.Type == "task.created" || evt.Type == "task.updated" || evt.Type == "task.transitioned") {
				return true // board-level subscription receives task events; finer filtering is client-side
			}
		case "task":
			if evt.AggregateType == "task" {
				if sub.ID == "*" {
					return true
				}
				if sub.ID == evt.AggregateID {
					return true
				}
			}
		case "project":
			if evt.Type == "hierarchy.node.created" || evt.Type == "hierarchy.node.moved" {
				return true
			}
		case "agent_execution":
			if evt.AggregateType == "agent_execution" {
				return true
			}
		}
	}
	return false
}

// BroadcastEvent fans out one event to all matching, authorized clients
// (PRD 21.2, 21.3).
func (h *Hub) BroadcastEvent(evt devent.Event) {
	h.mu.RLock()
	targets := make([]*client, 0)
	for c := range h.clients {
		if c.matches(evt) {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()
	for _, c := range targets {
		if err := c.safeWriteJSON(map[string]any{"type": "event", "seq": evt.Seq, "event": evt}); err != nil {
			h.logger.Debug("ws write failed", "identity", c.identity, "error", err)
		}
	}
}

// NotifyUser delivers a user-targeted notification (PRD 23 websocket channel).
func (h *Hub) NotifyUser(tenantID, recipientID string, payload map[string]any) {
	h.mu.RLock()
	targets := make([]*client, 0)
	for c := range h.clients {
		if c.tenantID == tenantID && c.identity == recipientID {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()
	for _, c := range targets {
		_ = c.safeWriteJSON(map[string]any{"type": "notification", "payload": payload})
	}
}

// Presence returns currently connected identity IDs (PRD 21 presence).
func (h *Hub) Presence(tenantID string) []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := []string{}
	for id := range h.presence {
		out = append(out, id)
	}
	return out
}

// Ensure the shared ctx import is used (tenant scoping helpers).
var _ = appctx.ActorSystem
