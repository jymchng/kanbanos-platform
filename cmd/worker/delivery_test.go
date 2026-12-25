package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	appnotification "github.com/kanbanos/platform/internal/application/notification"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
)

// webhookQueue holds due deliveries to an endpoint that never answers.
type webhookQueue struct {
	appnotification.Repository
	mu       sync.Mutex
	due      int
	recorded int
}

func (q *webhookQueue) ClaimWebhookDeliveries(_ context.Context, _ time.Time, limit int) ([]dnotification.WebhookDelivery, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := min(limit, q.due)
	q.due -= n
	out := make([]dnotification.WebhookDelivery, n)
	for i := range out {
		out[i] = dnotification.WebhookDelivery{TargetURL: "https://hangs.test", EndpointActive: true, MaxAttempts: 8}
	}
	return out, nil
}

func (q *webhookQueue) CompleteWebhookDelivery(context.Context, string, appnotification.WebhookAttemptResult) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.recorded++
	return nil
}

// hangingEndpoint never answers; the request ends at the production timeout.
type hangingEndpoint struct{}

func (hangingEndpoint) RoundTrip(r *http.Request) (*http.Response, error) {
	select {
	case <-r.Context().Done():
		return nil, r.Context().Err()
	case <-time.After(appnotification.DefaultWebhookConfig().HTTPTimeout):
		return nil, errors.New("timeout")
	}
}

func TestHangingWebhookDoesNotDelayEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const poll = 2 * time.Second
		queue := &webhookQueue{due: 100}
		svc := appnotification.NewService(queue, nil, appnotification.WithHTTPClient(&http.Client{Transport: hangingEndpoint{}}))
		ctx, cancel := context.WithCancel(context.Background())
		wait := startDelivery(ctx, "webhook", poll, svc.DeliverDueWebhooks, slog.New(slog.NewTextHandler(io.Discard, nil)))

		wake := make(chan struct{}, 1)
		consumed := make(chan time.Time, 1000)
		startLoop(t, &loop{
			batchSize: 50, pollInterval: time.Hour, wake: wake, // only the wake-up can be in time
			consume: func(context.Context) (int, error) { consumed <- time.Now(); return 0, nil },
		})
		<-consumed // the fetch at startup
		time.Sleep(3 * time.Second)
		committed := time.Now()
		wake <- struct{}{}
		delay := (<-consumed).Sub(committed)
		t.Logf("event consumed %v after its commit", delay)
		if delay > poll {
			t.Errorf("event was consumed %v after its commit, want at most %v", delay, poll)
		}

		// 5 batches of 20, 8 at a time: 5 x 3 timeouts after the first tick.
		time.Sleep(poll + 5*30*time.Second - 3*time.Second)
		synctest.Wait()
		queue.mu.Lock()
		if queue.recorded != 100 {
			t.Errorf("recorded attempts = %d, want 100", queue.recorded)
		}
		queue.mu.Unlock()
		cancel()
		wait()
	})
}

func TestStartDeliveryBacksOffAfterAnErrorAndStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		calls := make(chan time.Time, 100)
		wait := startDelivery(ctx, "webhook", 2*time.Second, func(context.Context, int) (int, error) {
			calls <- time.Now()
			return 3, errors.New("database down")
		}, slog.New(slog.NewTextHandler(io.Discard, nil)))
		time.Sleep(7 * time.Second)
		cancel()
		wait()
		if len(calls) != 3 {
			t.Errorf("calls in 7 s = %d, want one per 2 s interval", len(calls))
		}
	})
}
