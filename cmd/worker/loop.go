package main

import (
	"context"
	"time"
)

// loop is the worker's scheduler. It drains the outbox without pausing while
// batches come back full and otherwise blocks until it is woken, the poll
// interval has passed since the last fetch, or a periodic job is due.
type loop struct {
	batchSize    int
	pollInterval time.Duration
	// wake signals that events may be waiting. It is only a hint: the poll
	// interval bounds how long a lost signal can delay an event.
	wake <-chan struct{}
	// consume handles one batch and returns how many events it held.
	consume func(ctx context.Context) (int, error)

	webhookTick <-chan time.Time
	webhooks    func(ctx context.Context)
	emailTick   <-chan time.Time
	emails      func(ctx context.Context)
	dueTick     <-chan time.Time
	dueScan     func(ctx context.Context)
	gcTick      <-chan time.Time
	gc          func(ctx context.Context)
}

// run blocks until ctx is cancelled.
func (l *loop) run(ctx context.Context) {
	poll := time.NewTimer(l.pollInterval)
	defer poll.Stop()
	fetch := true // drain whatever accumulated before startup
	wake := l.wake
	for {
		if fetch {
			n, err := l.consume(ctx)
			fetch = err == nil && n >= l.batchSize
			wake = l.wake
			if err != nil {
				// Back off for a full interval even if events keep arriving.
				wake = nil
			}
			poll.Reset(l.pollInterval)
		}
		if fetch {
			// More events are waiting: run only the jobs already due.
			select {
			case <-ctx.Done():
				return
			case <-l.webhookTick:
				l.webhooks(ctx)
			case <-l.emailTick:
				if l.emails != nil {
					l.emails(ctx)
				}
			case <-l.dueTick:
				l.dueScan(ctx)
			case <-l.gcTick:
				if l.gc != nil {
					l.gc(ctx)
				}
			default:
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-l.webhookTick:
			l.webhooks(ctx)
		case <-l.emailTick:
			if l.emails != nil {
				l.emails(ctx)
			}
		case <-l.dueTick:
			l.dueScan(ctx)
		case <-l.gcTick:
			if l.gc != nil {
				l.gc(ctx)
			}
		case <-wake:
			fetch = true
		case <-poll.C:
			fetch = true
		}
	}
}
