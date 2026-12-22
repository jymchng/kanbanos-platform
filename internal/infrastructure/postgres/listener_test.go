package postgres

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

type fakeNotifyConn struct {
	mu       sync.Mutex
	listened []string
	notes    chan *pgconn.Notification
	broken   chan struct{}
	closed   chan struct{}
}

func newFakeNotifyConn() *fakeNotifyConn {
	return &fakeNotifyConn{
		notes:  make(chan *pgconn.Notification),
		broken: make(chan struct{}),
		closed: make(chan struct{}),
	}
}

func (c *fakeNotifyConn) Listen(_ context.Context, channel string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.listened = append(c.listened, channel)
	return nil
}

func (c *fakeNotifyConn) WaitForNotification(ctx context.Context) (*pgconn.Notification, error) {
	select {
	case n := <-c.notes:
		return n, nil
	case <-c.broken:
		return nil, errors.New("connection lost")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *fakeNotifyConn) Close(context.Context) error {
	close(c.closed)
	return nil
}

func (c *fakeNotifyConn) notify(t *testing.T, channel, payload string) {
	t.Helper()
	select {
	case c.notes <- &pgconn.Notification{Channel: channel, Payload: payload}:
	case <-time.After(5 * time.Second):
		t.Fatal("listener is not reading notifications")
	}
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func wantNotified(t *testing.T, sub *Subscription) {
	t.Helper()
	if ok, err := sub.Wait(context.Background(), 5*time.Second); !ok || err != nil {
		t.Fatalf("Wait = %v, %v; want a notification", ok, err)
	}
}

func wantQuiet(t *testing.T, sub *Subscription) {
	t.Helper()
	if ok, err := sub.Wait(context.Background(), 20*time.Millisecond); ok || err != nil {
		t.Fatalf("Wait = %v, %v; want the poll fallback", ok, err)
	}
}

func TestListenerSharesOneConnectionAcrossChannelsAndWaiters(t *testing.T) {
	conn := newFakeNotifyConn()
	connects := 0
	l := newListener(discardLogger(), func(context.Context) (notifyConn, error) {
		connects++
		return conn, nil
	}, "a", "b")
	a1 := l.Subscribe("a", nil)
	a2 := l.Subscribe("a", nil)
	b := l.Subscribe("b", func(payload string) bool { return payload == "mine" })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Run(ctx); close(done) }()

	// Every waiter is woken once LISTEN is active, to cover missed events.
	for _, sub := range []*Subscription{a1, a2, b} {
		wantNotified(t, sub)
	}

	conn.notify(t, "a", "")
	wantNotified(t, a1)
	wantNotified(t, a2)
	wantQuiet(t, b)

	conn.notify(t, "b", "other")
	conn.notify(t, "b", "mine")
	wantNotified(t, b)
	wantQuiet(t, b)
	wantQuiet(t, a1)

	// Notifications coalesce, and one that precedes Wait is kept.
	conn.notify(t, "a", "")
	conn.notify(t, "a", "")
	conn.notify(t, "b", "other") // the listener has dispatched both "a"s
	wantNotified(t, a1)
	wantQuiet(t, a1)

	// a2 still holds the wake-up from the burst; after Close it gets no more.
	wantNotified(t, a2)
	a2.Close()
	a2.Close()
	conn.notify(t, "a", "")
	wantNotified(t, a1)
	wantQuiet(t, a2)

	cancel()
	<-done
	<-conn.closed
	if connects != 1 {
		t.Errorf("connections = %d, want 1", connects)
	}
	if len(conn.listened) != 2 {
		t.Errorf("LISTEN issued for %v, want a and b", conn.listened)
	}
}

func TestListenerReconnectsWithBackoffAndWakesWaiters(t *testing.T) {
	first, second := newFakeNotifyConn(), newFakeNotifyConn()
	var attempts []time.Time
	l := newListener(discardLogger(), func(context.Context) (notifyConn, error) {
		attempts = append(attempts, time.Now())
		switch len(attempts) {
		case 1:
			return first, nil
		case 5:
			return second, nil
		default:
			return nil, errors.New("refused")
		}
	}, "a")
	l.minBackoff, l.maxBackoff = 20*time.Millisecond, 40*time.Millisecond
	sub := l.Subscribe("a", nil)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Run(ctx); close(done) }()

	wantNotified(t, sub)
	close(first.broken)
	wantNotified(t, sub) // woken by the reconnect, without any NOTIFY
	second.notify(t, "a", "")
	wantNotified(t, sub)

	cancel()
	<-done
	<-first.closed
	<-second.closed
	if len(attempts) != 5 {
		t.Fatalf("connection attempts = %d, want 5", len(attempts))
	}
	for i, want := range []time.Duration{20, 40, 40, 40} {
		if gap := attempts[i+1].Sub(attempts[i]); gap < want*time.Millisecond {
			t.Errorf("attempt %d came after %v, want at least %v", i+2, gap, want*time.Millisecond)
		}
	}
}

func TestSubscriptionWaitHonoursCancellationAndPollFallback(t *testing.T) {
	l := newListener(discardLogger(), nil, "a") // never connected
	sub := l.Subscribe("a", nil)
	wantQuiet(t, sub)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if ok, err := sub.Wait(ctx, time.Hour); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait = %v, %v; want context.Canceled", ok, err)
	}
}

func TestListenerStopsWhileBackingOff(t *testing.T) {
	failed := make(chan struct{}, 1)
	l := newListener(discardLogger(), func(context.Context) (notifyConn, error) {
		failed <- struct{}{}
		return nil, errors.New("refused")
	}, "a")
	l.minBackoff = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Run(ctx); close(done) }()
	<-failed
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop on cancellation")
	}
}
