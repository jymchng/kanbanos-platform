package websocket

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
)

const (
	tailBatchSize = 500
	// overlapWindow is how late a row may become visible and still be
	// delivered. A transaction takes its sequence number (and notification
	// timestamp) before it commits, so rows can appear behind the position
	// already read.
	overlapWindow = time.Minute
	maxGaps       = 1000
)

// tail is the hub's position in the event log and the inbox table.
type tail struct {
	seq  int64
	gaps []gap // skipped sequence numbers, ascending

	// notifiedAt is when the inbox was last read successfully; sent holds
	// the notifications already read from the overlap before that.
	notifiedAt time.Time
	sent       map[string]time.Time
}

// gap is a sequence number that was missing when the tail passed it: its
// transaction rolled back, or has not committed yet.
type gap struct {
	seq   int64
	since time.Time
}

// advance moves past seq, or fills the gap it left earlier.
func (t *tail) advance(seq int64, now time.Time) {
	if seq <= t.seq {
		for i, g := range t.gaps {
			if g.seq == seq {
				t.gaps = append(t.gaps[:i], t.gaps[i+1:]...)
				return
			}
		}
		return
	}
	for s := max(t.seq+1, seq-maxGaps); s < seq; s++ {
		t.gaps = append(t.gaps, gap{s, now})
	}
	t.trim()
	t.seq = seq
}

func (t *tail) trim() {
	if extra := len(t.gaps) - maxGaps; extra > 0 {
		t.gaps = append(t.gaps[:0], t.gaps[extra:]...)
	}
}

// expire gives up on gaps that were already overdue at the time given.
func (t *tail) expire(at time.Time) {
	kept := t.gaps[:0]
	for _, g := range t.gaps {
		if at.Sub(g.since) < overlapWindow {
			kept = append(kept, g)
		}
	}
	t.gaps = kept
}

func (t *tail) missing() []int64 {
	out := make([]int64, len(t.gaps))
	for i, g := range t.gaps {
		out[i] = g.seq
	}
	return out
}

// startTail positions the tail at the end of the log if it is not running.
// The caller must have acquired a connection, which keeps the tail alive.
func (h *Hub) startTail(ctx context.Context) error {
	if h.source == nil {
		return nil
	}
	h.startMu.Lock()
	defer h.startMu.Unlock()
	h.mu.Lock()
	running := h.tail != nil
	h.mu.Unlock()
	if running {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	now := time.Now()
	head, missing, err := h.source.EventHead(ctx)
	if err != nil {
		return err
	}
	t := &tail{seq: head, notifiedAt: now, sent: make(map[string]time.Time)}
	for _, seq := range missing {
		t.gaps = append(t.gaps, gap{seq, now})
	}
	t.trim()
	h.mu.Lock()
	h.tail = t
	h.mu.Unlock()
	select {
	case h.started <- struct{}{}:
	default:
	}
	return nil
}

// currentTail returns the running tail. It stops the tail when no connection
// is left, so that an idle server does not query the database.
func (h *Hub) currentTail() *tail {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.open == 0 {
		h.tail = nil
	}
	return h.tail
}

// Run delivers new events and notifications until ctx is cancelled. The two
// channels carry wake-ups, which are only hints: the tables are also read
// every pollFallback. Call it once, in its own goroutine.
func (h *Hub) Run(ctx context.Context, eventsWake, notificationsWake <-chan struct{}) {
	timer := time.NewTimer(h.poll)
	defer timer.Stop()
	readEvents, readNotifications := true, true
	for {
		t := h.currentTail()
		if t == nil {
			select {
			case <-ctx.Done():
				return
			case <-h.started:
				readEvents, readNotifications = true, true
				continue
			}
		}
		var err error
		if readEvents {
			err = h.pumpEvents(ctx, t)
		}
		if readNotifications && err == nil {
			err = h.pumpNotifications(ctx, t)
		}
		events, notifications := eventsWake, notificationsWake
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			h.logger.Error("websocket delivery failed, retrying", "error", err, "retry_in", h.poll.String())
			// Do not retry faster than the poll while wake-ups keep coming.
			events, notifications = nil, nil
		}
		readEvents, readNotifications = false, false
		timer.Reset(h.poll)
		select {
		case <-ctx.Done():
			return
		case <-events:
			readEvents = true
		case <-notifications:
			readNotifications = true
		case <-h.started:
			readEvents, readNotifications = true, true
		case <-timer.C:
			readEvents, readNotifications = true, true
		}
	}
}

// pumpEvents broadcasts everything that became visible since the last read.
func (h *Hub) pumpEvents(ctx context.Context, t *tail) error {
	for {
		started, before := time.Now(), t.seq
		queryCtx, cancel := context.WithTimeout(ctx, queryTimeout)
		events, err := h.source.EventsAfter(queryCtx, t.seq, t.missing(), tailBatchSize)
		cancel()
		if err != nil {
			return err
		}
		limited := map[string][]devent.Event{} // by tenant
		for _, evt := range events {
			if _, known := limited[evt.TenantID]; !known {
				limits, err := h.limitsReading(ctx, evt.TenantID)
				if err != nil {
					return err
				}
				if limits {
					limited[evt.TenantID] = []devent.Event{}
				}
			}
		}
		t.expire(started)
		fresh := 0
		for _, evt := range events {
			if evt.Seq > before {
				fresh++
			}
			t.advance(evt.Seq, started)
			clients := h.tenantClients(evt.TenantID)
			if len(clients) == 0 {
				continue
			}
			if waiting, limits := limited[evt.TenantID]; limits {
				limited[evt.TenantID] = append(waiting, evt)
				continue
			}
			frame := eventFrame(evt)
			for _, c := range clients {
				c.deliver(evt, frame)
			}
		}
		for tenantID, events := range limited {
			if len(events) == 0 {
				continue
			}
			if slices.ContainsFunc(events, func(evt devent.Event) bool { return evt.Type == devent.TypeNodeMoved }) {
				h.ReloadScopes() // before any of these events is checked
			}
			batch := &limitedBatch{events: events, places: h.placesOf(ctx, tenantID, events)}
			for _, c := range h.tenantClients(tenantID) {
				c.hand(batch)
			}
		}
		if fresh < tailBatchSize {
			return nil
		}
	}
}

// pumpNotifications pushes new notifications to their connected recipients.
// It re-reads the overlap window and skips what it has already seen.
func (h *Hub) pumpNotifications(ctx context.Context, t *tail) error {
	started := time.Now()
	since := t.notifiedAt.Add(-overlapWindow)
	for id, createdAt := range t.sent {
		if createdAt.Before(since) {
			delete(t.sent, id)
		}
	}
	connected := h.recipients()
	if len(connected) == 0 {
		t.notifiedAt = started
		return nil
	}
	recipients := make([]dnotification.Recipient, 0, len(connected))
	for r := range connected {
		recipients = append(recipients, r)
	}
	for {
		exclude := make([]string, 0, len(t.sent))
		for id := range t.sent {
			exclude = append(exclude, id)
		}
		queryCtx, cancel := context.WithTimeout(ctx, queryTimeout)
		items, err := h.source.NotificationsFor(queryCtx, recipients, since, exclude, tailBatchSize)
		cancel()
		if err != nil {
			return err
		}
		for _, n := range items {
			clients := connected[dnotification.Recipient{TenantID: n.TenantID, IdentityID: n.RecipientID}]
			limits, err := h.limitsReading(ctx, n.TenantID)
			if err != nil {
				return err
			}
			t.sent[n.ID] = n.CreatedAt
			if limits {
				for _, c := range clients {
					c.hand(&limitedBatch{notifications: []dnotification.Notification{n}})
				}
				continue
			}
			frame, err := json.Marshal(map[string]any{"type": "notification", "payload": n})
			if err != nil {
				continue
			}
			for _, c := range clients {
				c.enqueue(frame)
			}
		}
		if len(items) < tailBatchSize {
			t.notifiedAt = started
			return nil
		}
	}
}

// recipients groups the connected clients by identity.
func (h *Hub) recipients() map[dnotification.Recipient][]*client {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[dnotification.Recipient][]*client)
	for tenantID, clients := range h.clients {
		for c := range clients {
			r := dnotification.Recipient{TenantID: tenantID, IdentityID: c.identityID}
			out[r] = append(out[r], c)
		}
	}
	return out
}
