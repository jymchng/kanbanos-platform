package notification

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	// deliveryBatchLimit ends a batch well before its 2-minute lease does, so
	// that a claimed delivery is not due again while this process sends it.
	deliveryBatchLimit = 90 * time.Second
	// deliveryStopGrace is how long deliveries already being sent may go on
	// after the worker was told to stop.
	deliveryStopGrace = 5 * time.Second
	// deliveryRecordTimeout bounds writing one outcome.
	deliveryRecordTimeout = 10 * time.Second

	webhookConcurrency = 8
	emailConcurrency   = 4 // mail servers often limit connections per client
)

// errDeliveryStopped is the cancellation cause of a delivery cut off by the
// shutdown of the worker, which says nothing about the receiver.
var errDeliveryStopped = errors.New("delivery stopped: the worker is shutting down")

// deliverEach sends a claimed batch, at most concurrency at a time, and
// returns once every started delivery has ended. When ctx ends it starts no
// more and gives those in flight deliveryStopGrace. What was not sent stays
// leased and becomes due again when the lease runs out. One delivery's error
// does not stop the others.
func deliverEach[D any](ctx context.Context, claimed []D, concurrency int, deliver func(context.Context, *D) error) (int, error) {
	sendCtx, stop := context.WithCancelCause(context.WithoutCancel(ctx))
	defer stop(nil)
	sendCtx, cancel := context.WithTimeout(sendCtx, deliveryBatchLimit)
	defer cancel()
	unwatch := context.AfterFunc(ctx, func() {
		select {
		case <-sendCtx.Done():
		case <-time.After(deliveryStopGrace):
			stop(errDeliveryStopped)
		}
	})
	defer unwatch()

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		processed int
		errs      []error
	)
	slots := make(chan struct{}, concurrency)
start:
	for i := range claimed {
		select {
		case <-ctx.Done():
			break start
		case <-sendCtx.Done():
			break start
		case slots <- struct{}{}:
		}
		if ctx.Err() != nil {
			break // select picks at random when both are ready
		}
		wg.Go(func() {
			defer func() { <-slots }()
			err := deliver(sendCtx, &claimed[i])
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			processed++
		})
	}
	wg.Wait()
	return processed, errors.Join(errs...)
}

// deliveryStopped reports whether a send failed because the worker is
// shutting down. Such an attempt is not recorded.
func deliveryStopped(ctx context.Context) bool {
	return context.Cause(ctx) == errDeliveryStopped
}

// recordContext lets an outcome be recorded after the send context ended: a
// delivery that went out must not go out again only because time ran out.
func recordContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), deliveryRecordTimeout)
}
