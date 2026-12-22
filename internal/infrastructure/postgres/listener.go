package postgres

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// EventsChannel is notified, inside the publishing transaction, whenever
// events are appended to the outbox. The payload is empty so PostgreSQL
// collapses all events of one transaction into a single notification.
const EventsChannel = "kanbanos_events"

// NotificationsChannel is notified, with an empty payload, inside the
// transaction that creates an in-app notification.
const NotificationsChannel = "kanbanos_notifications"

const (
	// DefaultPollFallback bounds a wait whose caller gave no usable limit.
	DefaultPollFallback = 2 * time.Second

	listenerMinBackoff     = 250 * time.Millisecond
	listenerMaxBackoff     = 30 * time.Second
	listenerConnectTimeout = 10 * time.Second
)

// notifyConn is the part of a PostgreSQL connection the listener needs.
type notifyConn interface {
	Listen(ctx context.Context, channel string) error
	WaitForNotification(ctx context.Context) (*pgconn.Notification, error)
	Close(ctx context.Context) error
}

// Listener shares one dedicated LISTEN connection between any number of
// subscriptions on a fixed set of channels.
//
// Notifications are hints, never the data: they are lost while the connection
// is down. The listener therefore wakes every subscription after each
// (re)connect, and Subscription.Wait always returns after a bounded time so
// the caller re-reads the table. Create a subscription before the first read;
// a notification that arrives between that read and Wait is then retained.
type Listener struct {
	channels   []string
	connect    func(ctx context.Context) (notifyConn, error)
	logger     *slog.Logger
	minBackoff time.Duration
	maxBackoff time.Duration

	mu   sync.Mutex
	subs map[string]map[*Subscription]struct{}
}

// NewListener creates a listener for the given channels. It opens its own
// connection, outside the pool, once Run is called.
func (s *Store) NewListener(logger *slog.Logger, channels ...string) *Listener {
	cfg := s.pool.Config().ConnConfig
	return newListener(logger, func(ctx context.Context) (notifyConn, error) {
		conn, err := pgx.ConnectConfig(ctx, cfg.Copy())
		if err != nil {
			return nil, err
		}
		return pgNotifyConn{conn}, nil
	}, channels...)
}

func newListener(logger *slog.Logger, connect func(context.Context) (notifyConn, error), channels ...string) *Listener {
	subs := make(map[string]map[*Subscription]struct{}, len(channels))
	for _, ch := range channels {
		subs[ch] = map[*Subscription]struct{}{}
	}
	return &Listener{
		channels: channels, connect: connect, logger: logger,
		minBackoff: listenerMinBackoff, maxBackoff: listenerMaxBackoff,
		subs: subs,
	}
}

// Run holds the LISTEN connection until ctx is cancelled, reconnecting with
// exponential backoff. Call it once, in its own goroutine.
func (l *Listener) Run(ctx context.Context) {
	backoff := l.minBackoff
	for {
		listening, err := l.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if listening {
			backoff = l.minBackoff
		}
		l.logger.Warn("notification listener disconnected, waiters fall back to polling",
			"error", err, "retry_in", backoff.String())
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = min(backoff*2, l.maxBackoff)
	}
}

// session runs one connection until it fails. It reports whether LISTEN was
// established, which resets the backoff.
func (l *Listener) session(ctx context.Context) (listening bool, err error) {
	setupCtx, cancel := context.WithTimeout(ctx, listenerConnectTimeout)
	defer cancel()
	conn, err := l.connect(setupCtx)
	if err != nil {
		return false, fmt.Errorf("connect: %w", err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = conn.Close(closeCtx)
	}()
	for _, ch := range l.channels {
		if err := conn.Listen(setupCtx, ch); err != nil {
			return false, fmt.Errorf("listen %s: %w", ch, err)
		}
	}
	// Anything notified before this point may have been missed.
	l.wakeAll()
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return true, err
		}
		l.dispatch(n.Channel, n.Payload)
	}
}

func (l *Listener) wakeAll() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, subs := range l.subs {
		for sub := range subs {
			sub.wake()
		}
	}
}

func (l *Listener) dispatch(channel, payload string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for sub := range l.subs[channel] {
		if sub.match == nil || sub.match(payload) {
			sub.wake()
		}
	}
}

// Subscribe registers a waiter for one of the listener's channels. match, when
// not nil, selects payloads; it runs on the listener goroutine and must be
// fast and must not call back into the listener. Close the subscription when
// done. Subscribing to a channel the listener was not created with is a
// programming error and panics.
func (l *Listener) Subscribe(channel string, match func(payload string) bool) *Subscription {
	l.mu.Lock()
	defer l.mu.Unlock()
	subs, ok := l.subs[channel]
	if !ok {
		panic(fmt.Sprintf("postgres: listener has no channel %q", channel))
	}
	sub := &Subscription{listener: l, channel: channel, match: match, ch: make(chan struct{}, 1)}
	subs[sub] = struct{}{}
	return sub
}

// Subscription is one waiter. Notifications coalesce: any number of them
// between two waits produce a single wake-up.
type Subscription struct {
	listener *Listener
	channel  string
	match    func(payload string) bool
	ch       chan struct{}
}

func (s *Subscription) wake() {
	select {
	case s.ch <- struct{}{}:
	default:
	}
}

// C delivers wake-ups for callers that select over several sources. Such
// callers must add their own poll timer; Wait has one built in.
func (s *Subscription) C() <-chan struct{} { return s.ch }

// Wait blocks until a notification arrives, poll elapses or ctx is done. It
// reports whether it was notified; the caller re-reads its data either way.
// The error is ctx.Err() or nil. A poll that is not positive means
// DefaultPollFallback, so a wait can never depend on notifications alone.
func (s *Subscription) Wait(ctx context.Context, poll time.Duration) (notified bool, err error) {
	if poll <= 0 {
		poll = DefaultPollFallback
	}
	timer := time.NewTimer(poll)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-s.ch:
		return true, nil
	case <-timer.C:
		return false, nil
	}
}

// Close unregisters the subscription. It is safe to call more than once.
func (s *Subscription) Close() {
	s.listener.mu.Lock()
	defer s.listener.mu.Unlock()
	delete(s.listener.subs[s.channel], s)
}

type pgNotifyConn struct{ *pgx.Conn }

func (c pgNotifyConn) Listen(ctx context.Context, channel string) error {
	_, err := c.Exec(ctx, "LISTEN "+pgx.Identifier{channel}.Sanitize())
	return err
}
