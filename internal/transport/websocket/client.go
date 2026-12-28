package websocket

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	devent "github.com/kanbanos/platform/internal/domain/event"
)

const (
	replayPageSize = 500
	// ReplayWindow bounds the log entries read for one replay request. A
	// client resuming from an older cursor is told so instead of silently
	// getting a partial replay; see docs/architecture/event-architecture.md.
	ReplayWindow = 5000
	// deliveredWindow is how many sequence numbers a connection remembers to
	// avoid sending an event twice. It covers a full replay.
	deliveredWindow = ReplayWindow + sendQueueSize
)

// Subscription identifies what a client listens to (PRD 21.1).
type Subscription struct {
	Type string // board | task | project | agent_execution | all
	ID   string
}

// session is the verified token behind a connection.
type session struct {
	tenantID     string
	identityID   string
	credentialID string
	expiresAt    time.Time // zero when the token does not expire
}

// client is one connection. writeLoop is its only writer; everything else
// hands frames over through the send queue or the replay channel.
type client struct {
	session
	conn   *websocket.Conn
	cancel context.CancelFunc

	// send holds live frames. A client that lets it fill up is dropped, so it
	// never delays the others.
	send chan []byte
	// replay carries frames whose producer waits for the client.
	replay chan []byte
	// limited carries what must be checked against the owner's ReadScope first.
	limited chan *limitedBatch
	sight   sight

	mu        sync.Mutex
	subs      map[Subscription]bool
	delivered seqWindow
	// While a replay runs, live events wait in held so that sequence numbers
	// reach the client in order and it can resume from the last one.
	replaying bool
	held      []heldEvent

	closeOnce sync.Once
	closeCode int
	closeText string
}

type heldEvent struct {
	seq   int64
	frame []byte
}

func newClient(conn *websocket.Conn, s session, cancel context.CancelFunc) *client {
	return &client{
		session: s, conn: conn, cancel: cancel,
		send: make(chan []byte, sendQueueSize), replay: make(chan []byte),
		limited: make(chan *limitedBatch, limitedQueueSize),
		subs:    make(map[Subscription]bool),
	}
}

// close ends the connection. The first call decides the code and reason.
func (c *client) close(code int, reason string) {
	c.closeOnce.Do(func() {
		c.closeCode, c.closeText = code, reason
		c.cancel()
		// Release a write that is blocked on a peer that stopped reading.
		_ = c.conn.NetConn().SetWriteDeadline(time.Now().Add(closeGrace))
	})
}

// writeLoop writes frames and pings until ctx is cancelled or a write fails,
// then closes the connection, which also ends the read loop.
func (c *client) writeLoop(ctx context.Context) {
	defer func() { _ = c.conn.Close() }()
	ping := time.NewTicker(pingPeriod)
	defer ping.Stop()
	for {
		var err error
		select {
		case <-ctx.Done():
			// Fixes the code if the request context, not close, ended ctx.
			c.close(websocket.CloseGoingAway, "")
			_ = c.conn.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(c.closeCode, c.closeText), time.Now().Add(closeGrace))
			return
		case frame := <-c.send:
			err = c.write(websocket.TextMessage, frame)
		case frame := <-c.replay:
			err = c.write(websocket.TextMessage, frame)
		case <-ping.C:
			err = c.write(websocket.PingMessage, nil)
		}
		if err != nil {
			c.close(websocket.CloseAbnormalClosure, "")
			return
		}
	}
}

func (c *client) write(messageType int, data []byte) error {
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
	return c.conn.WriteMessage(messageType, data)
}

// enqueue hands a live frame to the writer without waiting.
func (c *client) enqueue(frame []byte) {
	select {
	case c.send <- frame:
	default:
		c.close(websocket.CloseTryAgainLater, "client is too slow")
	}
}

func (c *client) enqueueJSON(v any) {
	if frame, err := json.Marshal(v); err == nil {
		c.enqueue(frame)
	}
}

// deliver sends a live event if the client subscribed to it and has not
// received it yet.
func (c *client) deliver(evt devent.Event, frame []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.matches(evt) {
		return
	}
	if c.replaying {
		if len(c.held) == sendQueueSize {
			c.close(websocket.CloseTryAgainLater, "client is too slow")
			return
		}
		c.held = append(c.held, heldEvent{evt.Seq, frame})
		return
	}
	if c.delivered.add(evt.Seq) {
		c.enqueue(frame)
	}
}

// matches reports whether one of the client's subscriptions covers evt. The
// caller holds c.mu.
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
			if evt.AggregateType == "task" && (sub.ID == "*" || sub.ID == evt.AggregateID) {
				return true
			}
		case "project":
			if evt.Type == devent.TypeNodeMoved {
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

// subscribe adds subscriptions, up to maxSubscriptions, and returns how many
// the client has.
func (c *client) subscribe(types, ids []string) int {
	if len(ids) == 0 {
		ids = []string{"*"}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range types {
		switch t {
		case "all", "board", "task", "project", "agent_execution":
		default:
			continue
		}
		for _, id := range ids {
			if len(c.subs) < maxSubscriptions {
				c.subs[Subscription{Type: t, ID: id}] = true
			}
		}
	}
	return len(c.subs)
}

func (c *client) unsubscribe() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.subs)
}

// clientMessage is anything a client may send.
type clientMessage struct {
	Type   string   `json:"type"`
	Types  []string `json:"types"` // subscription types: board|task|project|agent_execution|all
	IDs    []string `json:"ids"`
	Replay *struct {
		SinceSeq int64 `json:"since_seq"`
	} `json:"replay"`
}

// readLoop handles client messages until the connection ends.
func (h *Hub) readLoop(ctx context.Context, c *client) {
	c.conn.SetReadLimit(readLimit)
	alive := func(string) error { return c.conn.SetReadDeadline(time.Now().Add(pongWait)) }
	c.conn.SetPongHandler(alive)
	for {
		// Any message proves the peer is alive, and handling the previous one
		// may have taken a while.
		_ = alive("")
		var msg clientMessage
		if err := c.conn.ReadJSON(&msg); err != nil {
			return
		}
		switch msg.Type {
		case "subscribe":
			c.enqueueJSON(map[string]any{"type": "subscribed", "subscriptions": c.subscribe(msg.Types, msg.IDs)})
		case "unsubscribe":
			c.unsubscribe()
		case "replay":
			if msg.Replay != nil && h.source != nil {
				h.replay(ctx, c, msg.Replay.SinceSeq)
			}
		case "ping":
			c.enqueueJSON(map[string]any{"type": "pong", "time": time.Now().UTC()})
		}
	}
}

// replay sends the subscribed events above sinceSeq that this connection has
// not received yet, then the live events that arrived meanwhile.
func (h *Hub) replay(ctx context.Context, c *client, sinceSeq int64) {
	requested := sinceSeq
	c.mu.Lock()
	c.replaying = true
	c.mu.Unlock()

	scanned := 0
	bounded := false
	for scanned < ReplayWindow {
		queryCtx, cancel := context.WithTimeout(ctx, queryTimeout)
		events, err := h.source.ReplaySince(queryCtx, c.tenantID, sinceSeq, replayPageSize)
		cancel()
		var limited bool
		if err == nil {
			limited, err = h.limitsReading(ctx, c.tenantID)
		}
		var frames [][]byte
		if limited && len(events) > 0 {
			frames, err = h.framesFor(ctx, c, events, h.placesOf(ctx, c.tenantID, events))
		}
		if err != nil {
			if ctx.Err() == nil {
				// The client resumes from its last event when it reconnects;
				// going on would hide the gap from it.
				h.logger.Warn("websocket replay failed", "error", err)
				c.close(websocket.CloseInternalServerErr, "replay failed")
			}
			return
		}
		for i, evt := range events {
			sinceSeq = evt.Seq
			if limited && frames[i] == nil {
				continue
			}
			c.mu.Lock()
			wanted := c.matches(evt) && c.delivered.add(evt.Seq)
			c.mu.Unlock()
			if !wanted {
				continue
			}
			var frame []byte
			if limited {
				frame = frames[i]
			} else {
				frame = eventFrame(evt)
			}
			if !c.sendReplay(ctx, frame) {
				return
			}
		}
		scanned += len(events)
		if len(events) < replayPageSize {
			break
		}
		if scanned >= ReplayWindow {
			bounded = true
		}
	}
	// Only claim the cursor is too old when events really remain: a full last
	// page may also be the end of the log.
	windowExceeded := bounded && h.hasEventsAfter(ctx, c.tenantID, sinceSeq)

	for {
		c.mu.Lock()
		held := c.held
		c.held = nil
		if len(held) == 0 {
			c.replaying = false
			c.mu.Unlock()
			if windowExceeded {
				// Sent after every replayed frame, so the client's cursor is
				// the last event it actually received.
				c.enqueueJSON(map[string]any{
					"type": "replay_window_exceeded", "since_seq": requested,
					"last_seq": sinceSeq, "window": ReplayWindow,
				})
			}
			return
		}
		c.mu.Unlock()
		for _, e := range held {
			c.mu.Lock()
			wanted := c.delivered.add(e.seq)
			c.mu.Unlock()
			if wanted && !c.sendReplay(ctx, e.frame) {
				return
			}
		}
	}
}

// hasEventsAfter reports whether the tenant log has an event above seq. When
// the check itself fails it reports true: telling the client to reload is
// safe, resuming silently is not.
func (h *Hub) hasEventsAfter(ctx context.Context, tenantID string, seq int64) bool {
	queryCtx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	events, err := h.source.ReplaySince(queryCtx, tenantID, seq, 1)
	if err != nil {
		if ctx.Err() == nil {
			h.logger.Warn("websocket replay window check failed", "error", err)
		}
		return true
	}
	return len(events) > 0
}

// sendReplay waits until the writer takes the frame. It reports false when
// the connection ended instead.
func (c *client) sendReplay(ctx context.Context, frame []byte) bool {
	select {
	case c.replay <- frame:
		return true
	case <-ctx.Done():
		return false
	}
}

// eventFrame encodes an event without its payload. Unless the tenant limits
// reading, every subscriber in it receives the frame, so it only carries ids
// and types; clients fetch the content through the REST API.
func eventFrame(evt devent.Event) []byte {
	evt.Payload = nil
	frame, _ := json.Marshal(map[string]any{"type": "event", "seq": evt.Seq, "event": evt})
	return frame
}

// seqWindow remembers the last deliveredWindow sequence numbers added.
type seqWindow struct {
	seen  map[int64]struct{}
	order []int64
	next  int // position in order to overwrite once it is full
}

// add records seq and reports whether it was new.
func (w *seqWindow) add(seq int64) bool {
	if _, ok := w.seen[seq]; ok {
		return false
	}
	if w.seen == nil {
		w.seen = make(map[int64]struct{})
	}
	if len(w.order) < deliveredWindow {
		w.order = append(w.order, seq)
	} else {
		delete(w.seen, w.order[w.next])
		w.order[w.next] = seq
		w.next = (w.next + 1) % deliveredWindow
	}
	w.seen[seq] = struct{}{}
	return true
}
