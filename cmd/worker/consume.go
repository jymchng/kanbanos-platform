package main

import (
	"context"
	"log/slog"
	"time"

	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/clock"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/observability"
)

// outboxBatchSize is the most events handled before periodic jobs get a turn.
const outboxBatchSize = 50

// maxEventFailures is how often in a row an event may fail as a whole before
// other events go ahead of it.
const maxEventFailures = 3

// consumer handles outbox events, each in its own transaction.
type consumer struct {
	store        *postgres.Store
	metrics      *observability.Metrics
	tracer       *observability.Tracer
	logger       *slog.Logger
	handle       func(ctx context.Context, evt devent.Event) error
	notifyPushes func(ctx context.Context, fromSeq int64) error

	// failures holds the events that could not be handled as a whole: the
	// database connection was lost, there was a deadlock, or a step failed and
	// even that could not be stored. After
	// maxEventFailures the event is left alone for setAsideFor and then tried
	// again, without end. Each worker counts for itself and forgets on restart,
	// which costs a few more attempts but never loses the event.
	failures    map[int64]eventFailures
	setAsideFor time.Duration
}

type eventFailures struct {
	count int
	last  time.Time
}

// setAside returns the events to leave alone for now, and forgets old failures
// of events that another worker has handled.
func (c *consumer) setAside(now time.Time) []int64 {
	var seqs []int64
	for seq, f := range c.failures {
		switch age := now.Sub(f.last); {
		case age > 10*c.setAsideFor:
			delete(c.failures, seq)
		case f.count >= maxEventFailures && age < c.setAsideFor:
			seqs = append(seqs, seq)
		}
	}
	return seqs
}

// failed counts a failure of the event itself. That all database connections
// were in use says nothing about the event, so it is tried again without being
// set aside.
func (c *consumer) failed(evt *devent.Event, now time.Time, err error) {
	if apperrors.Is(err, apperrors.CodeUnavailable) {
		return
	}
	if c.failures == nil {
		c.failures = map[int64]eventFailures{}
	}
	f := eventFailures{count: c.failures[evt.Seq].count + 1, last: now}
	c.failures[evt.Seq] = f
	c.logger.Error("handling an event failed", "seq", evt.Seq, "id", evt.ID, "event", evt.Type,
		"aggregate_id", evt.AggregateID, "failures", f.count, "set_aside", f.count >= maxEventFailures, "error", err)
}

// consumeBatch handles up to outboxBatchSize events and returns how many were
// completed. It stops at the first event that fails as a whole.
func (c *consumer) consumeBatch(ctx context.Context) (int, error) {
	start := time.Now()
	skip := c.setAside(clock.Now())
	consumed, firstSeq := 0, int64(0)
	batchCtx := ctx
	var batchSpan *observability.Span
	var err error
	for consumed < outboxBatchSize {
		var evt *devent.Event
		evt, err = c.store.ConsumeNext(batchCtx, skip, func(ctx context.Context, evt devent.Event) error {
			if batchSpan == nil { // idle polls leave no trace
				batchCtx, batchSpan = c.tracer.Start(batchCtx, "outbox.consume_batch", observability.SpanKindConsumer)
			}
			if parent, ok := observability.SpanContextFromContext(batchCtx); ok {
				ctx = observability.ContextWithSpanContext(ctx, parent)
			}
			return c.process(ctx, evt)
		})
		if err != nil && evt != nil && ctx.Err() == nil {
			c.failed(evt, clock.Now(), err)
		}
		if err != nil || evt == nil {
			break
		}
		delete(c.failures, evt.Seq)
		// Events of one batch need not come in sequence order.
		if consumed == 0 || evt.Seq < firstSeq {
			firstSeq = evt.Seq
		}
		consumed++
	}
	if batchSpan != nil {
		batchSpan.SetAttribute("outbox.batch_size", int64(consumed))
		batchSpan.End()
	}
	if consumed > 0 {
		c.metrics.ObserveOutboxBatch("ok", consumed, time.Since(start))
		// Only a hint: the pushers also poll.
		if err := c.notifyPushes(ctx, firstSeq); err != nil && ctx.Err() == nil {
			c.logger.Error("waking socket pushes failed", "error", err)
		}
	}
	if err != nil && ctx.Err() == nil {
		c.metrics.ObserveOutboxBatch("error", 0, time.Since(start))
		c.logger.Error("consume batch failed", "error", err)
	}
	return consumed, err
}

func (c *consumer) process(ctx context.Context, evt devent.Event) error {
	ctx, span := c.tracer.Start(ctx, "outbox.process "+evt.Type, observability.SpanKindConsumer,
		observability.String("event.id", evt.ID),
		observability.String("event.type", evt.Type),
		observability.String("event.aggregate_type", evt.AggregateType),
		observability.String("event.aggregate_id", evt.AggregateID),
		observability.String("tenant.id", evt.TenantID))
	defer span.End()
	if evt.WorkspaceID != nil {
		span.SetAttribute("workspace.id", *evt.WorkspaceID)
	}
	return c.handle(context.WithValue(ctx, eventSpanKey{}, span), evt)
}

// eventSpanKey holds the span of the event, on which failed steps are recorded.
type eventSpanKey struct{}
