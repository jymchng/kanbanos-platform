package websocket

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
)

// In a tenant that limits reading, every connection only gets what its owner
// may read (docs/architecture/policy-engine.md, "Limited reading"). The hub's
// tail hands new events to the connection, whose own goroutine asks the
// database, so that neither other connections nor other tenants wait for it.

const (
	// maxScopeAge bounds how long a connection uses what its owner could read,
	// when nothing told the hub about a change.
	maxScopeAge = time.Minute
	// scopeLoads bounds the connections that load it at the same time.
	scopeLoads = 4
	// limitedQueueSize is how many batches of events may wait for a connection.
	limitedQueueSize = 256
)

// Limiter tells which tenants limit reading, from memory, and what an identity
// may read (implemented by application/policy).
type Limiter interface {
	LimitsReading(ctx context.Context, tenantID string) (bool, error)
	ReadScope(ctx context.Context, tenantID string) (dpolicy.ReadScope, error)
}

// sight is what a connection may read, as last loaded.
type sight struct {
	mu     sync.Mutex
	scope  dpolicy.ReadScope
	loaded time.Time // zero before the first time
	epoch  int64
}

// limitedBatch is news for the connections of one tenant that limits reading.
type limitedBatch struct {
	events        []devent.Event
	places        func() (map[int64]dpolicy.EventPlace, error) // asks once
	notifications []dnotification.Notification
}

// ReloadScopes makes every connection of a tenant that limits reading load
// again what its owner may read before it sends the next event.
func (h *Hub) ReloadScopes() { h.scopeEpoch.Add(1) }

func (h *Hub) limitsReading(ctx context.Context, tenantID string) (bool, error) {
	if h.limiter == nil {
		return false, nil
	}
	return h.limiter.LimitsReading(ctx, tenantID)
}

// scopeOf returns what the owner of a connection may read.
func (h *Hub) scopeOf(ctx context.Context, c *client) (dpolicy.ReadScope, error) {
	c.sight.mu.Lock()
	defer c.sight.mu.Unlock()
	fresh := func() bool {
		return !c.sight.loaded.IsZero() && c.sight.epoch == h.scopeEpoch.Load() && time.Since(c.sight.loaded) < h.scopeAge
	}
	if fresh() {
		return c.sight.scope, nil
	}
	select {
	case h.scopeSlots <- struct{}{}:
		defer func() { <-h.scopeSlots }()
	case <-ctx.Done():
		return dpolicy.ReadScope{}, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	epoch, now := h.scopeEpoch.Load(), time.Now()
	scope, err := h.limiter.ReadScope(apppolicy.AsRecipient(ctx, c.tenantID, c.identityID), c.tenantID)
	if err != nil {
		return dpolicy.ReadScope{}, err
	}
	c.sight.scope, c.sight.loaded, c.sight.epoch = scope, now, epoch
	return scope, nil
}

// placesOf returns a function that looks up where the events' records are, at
// most once. It does not end with the connection that happens to ask first.
func (h *Hub) placesOf(ctx context.Context, tenantID string, events []devent.Event) func() (map[int64]dpolicy.EventPlace, error) {
	return sync.OnceValues(func() (map[int64]dpolicy.EventPlace, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), queryTimeout)
		defer cancel()
		seqs := make([]int64, len(events))
		for i, evt := range events {
			seqs[i] = evt.Seq
		}
		return h.source.EventPlaces(ctx, tenantID, seqs)
	})
}

// framesFor returns the frame of each event for one connection: nil when its
// owner may not know of the event.
func (h *Hub) framesFor(ctx context.Context, c *client, events []devent.Event, places func() (map[int64]dpolicy.EventPlace, error)) ([][]byte, error) {
	frames := make([][]byte, len(events))
	scope, err := h.scopeOf(ctx, c)
	if err != nil {
		return nil, err
	}
	var at map[int64]dpolicy.EventPlace
	if !scope.All {
		if at, err = places(); err != nil {
			return nil, err
		}
	}
	for i, evt := range events {
		place, known := at[evt.Seq]
		switch {
		case scope.All || known && scope.Event(place):
			frames[i] = eventFrame(evt)
		case known && scope.LeftWith(place):
			frames[i] = removalFrame(evt)
		}
	}
	return frames, nil
}

// removalFrame tells a connection that a card or node it could read is out of
// its sight. It does not say who moved it, nor where to.
func removalFrame(evt devent.Event) []byte {
	frame, _ := json.Marshal(map[string]any{"type": "event", "seq": evt.Seq, "removed": true, "event": map[string]any{
		"tenant_id": evt.TenantID, "workspace_id": evt.WorkspaceID, "type": evt.Type,
		"aggregate_type": evt.AggregateType, "aggregate_id": evt.AggregateID, "occurred_at": evt.OccurredAt,
	}})
	return frame
}

// hand gives a batch to the connection's own goroutine without waiting.
func (c *client) hand(batch *limitedBatch) {
	select {
	case c.limited <- batch:
	default:
		c.close(websocket.CloseTryAgainLater, "client is too slow")
	}
}

// limitLoop sends what was handed over, as far as the owner may read it. When
// it cannot find out, it ends the connection: the client reconnects and asks
// for everything since the last event it got.
func (h *Hub) limitLoop(ctx context.Context, c *client) {
	for {
		select {
		case <-ctx.Done():
			return
		case batch := <-c.limited:
			if err := h.deliverLimited(ctx, c, batch); err != nil {
				if ctx.Err() == nil {
					h.logger.Warn("websocket delivery with limited reading failed", "error", err)
					c.close(websocket.CloseInternalServerErr, "delivery failed")
				}
				return
			}
		}
	}
}

func (h *Hub) deliverLimited(ctx context.Context, c *client, batch *limitedBatch) error {
	if len(batch.notifications) > 0 {
		if err := h.notifyLimited(ctx, c, batch.notifications); err != nil {
			return err
		}
	}
	if !slices.ContainsFunc(batch.events, c.wants) {
		return nil
	}
	frames, err := h.framesFor(ctx, c, batch.events, batch.places)
	if err != nil {
		return err
	}
	for i, evt := range batch.events {
		if frames[i] != nil {
			c.deliver(evt, frames[i])
		}
	}
	return nil
}

func (h *Hub) notifyLimited(ctx context.Context, c *client, items []dnotification.Notification) error {
	scope, err := h.scopeOf(ctx, c)
	if err != nil {
		return err
	}
	ids := make([]string, len(items))
	for i, n := range items {
		ids[i] = n.ID
	}
	if !scope.All {
		ctx, cancel := context.WithTimeout(ctx, queryTimeout)
		defer cancel()
		if ids, err = h.source.ReadableNotifications(ctx, c.tenantID, scope, ids); err != nil {
			return err
		}
	}
	for _, n := range items {
		if slices.Contains(ids, n.ID) {
			c.enqueueJSON(map[string]any{"type": "notification", "payload": n})
		}
	}
	return nil
}

// wants reports whether the client subscribed to an event.
func (c *client) wants(evt devent.Event) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.matches(evt)
}

// scoping is the part of the Hub that limits reading.
type scoping struct {
	limiter    Limiter
	scopeAge   time.Duration
	scopeSlots chan struct{}
	scopeEpoch atomic.Int64
}
