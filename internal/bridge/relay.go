package bridge

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
)

// queue is an unbounded FIFO; its users bound what they put in.
type queue[T any] struct {
	mu    sync.Mutex
	items []T
	wake  chan struct{}
}

func newQueue[T any]() *queue[T] { return &queue[T]{wake: make(chan struct{}, 1)} }

func (q *queue[T]) push(v T) {
	q.mu.Lock()
	q.items = append(q.items, v)
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// pop returns the oldest item, waiting for one until ctx is done.
func (q *queue[T]) pop(ctx context.Context) (v T, ok bool) {
	for {
		if v, ok = q.tryPop(); ok {
			return v, true
		}
		select {
		case <-ctx.Done():
			return v, false
		case <-q.wake:
		}
	}
}

func (q *queue[T]) tryPop() (v T, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return v, false
	}
	v = q.items[0]
	q.items = q.items[1:]
	return v, true
}

// outgoing is a message this bridge is responsible for: the peer has not
// confirmed it yet, or KanbanOS could not be reached.
type outgoing struct {
	in      appagentmsg.SendInput
	expires time.Time
}

func newOutgoing(in appagentmsg.SendInput) *outgoing {
	return &outgoing{in: in, expires: time.Now().Add(time.Duration(in.TTLSeconds) * time.Second)}
}

// reserve takes one place among the messages this bridge is responsible for.
func (s *Server) reserve() bool {
	if s.held.Add(1) > int64(s.cfg.QueueLimit) {
		s.held.Add(-1)
		return false
	}
	return true
}

func (s *Server) release() { s.held.Add(-1) }

// relay stores a message in KanbanOS now.
func (s *Server) relay(ctx context.Context, in appagentmsg.SendInput) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
	defer cancel()
	receipt, err := s.cfg.Client.Send(ctx, in)
	if err != nil {
		return nil, err
	}
	s.relaySends.Add(1)
	return map[string]any{
		"path": "relay", "relay_id": receipt.ID, "recipients": receipt.Recipients,
		"skipped": receipt.Skipped, "duplicate": receipt.Duplicate,
	}, nil
}

// outboxLoop sends queued messages in order, waiting while KanbanOS cannot be
// reached. Every message has an idempotency key, so repeating one is safe.
func (s *Server) outboxLoop(ctx context.Context) {
	for {
		m, ok := s.outbox.pop(ctx)
		if !ok {
			return
		}
		s.sending.Store(true)
		for failures := 1; !s.sendQueued(ctx, m); failures++ {
			if !sleep(ctx, backoff(failures, 250*time.Millisecond, s.cfg.MaxBackoff)) {
				s.outbox.push(m) // for the last attempt at shutdown
				s.sending.Store(false)
				return
			}
		}
		s.sending.Store(false)
	}
}

// sendQueued tries once and reports whether the message is dealt with.
func (s *Server) sendQueued(ctx context.Context, m *outgoing) bool {
	if time.Now().After(m.expires) {
		s.drop(m, errors.New("it expired"))
		return true
	}
	_, err := s.relay(ctx, m.in)
	var api *APIError
	switch {
	case err == nil:
		s.release()
	case asAPI(err, &api) && api.Status == http.StatusTooManyRequests && ctx.Err() == nil:
		// It may be this recipient's mailbox; let the others go first.
		s.outbox.push(m)
		sleep(ctx, 250*time.Millisecond)
	case Retryable(err):
		return false
	default:
		s.drop(m, err)
	}
	return true
}

func (s *Server) drop(m *outgoing, reason error) {
	s.release()
	s.dropped.Add(1)
	s.log.Error("a queued message could not be delivered", "idempotency_key", m.in.IdempotencyKey, "error", reason)
}

// ackLoop confirms handled messages to KanbanOS. If the bridge stops first,
// KanbanOS delivers them again.
func (s *Server) ackLoop(ctx context.Context) {
	for {
		messageID, ok := s.acks.pop(ctx)
		if !ok {
			return
		}
		for failures := 1; !s.ackOnce(ctx, messageID); failures++ {
			if !sleep(ctx, backoff(failures, 250*time.Millisecond, s.cfg.MaxBackoff)) {
				s.acks.push(messageID)
				return
			}
		}
	}
}

func (s *Server) ackOnce(ctx context.Context, messageID string) bool {
	ctx, cancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
	defer cancel()
	_, err := s.cfg.Client.Ack(ctx, messageID)
	return err == nil || !Retryable(err)
}

// flush makes one last attempt for everything still queued at shutdown.
func (s *Server) flush(ctx context.Context) {
	for {
		messageID, ok := s.acks.tryPop()
		if !ok || !s.ackOnce(ctx, messageID) {
			break
		}
	}
	for {
		m, ok := s.outbox.tryPop()
		if !ok {
			return
		}
		if !s.sendQueued(ctx, m) {
			s.drop(m, errors.New("the bridge stopped while KanbanOS could not be reached"))
		}
	}
}

// receiveLoop keeps the local mailbox fed from KanbanOS, in order. When the
// mailbox is full the rest stays on the server.
func (s *Server) receiveLoop(ctx context.Context) {
	var cursor int64
	failures := 0
	for ctx.Err() == nil {
		if !s.mailbox.hasRoom() {
			sleep(ctx, fullPoll)
			continue
		}
		page, err := s.cfg.Client.Receive(ctx, appagentmsg.ReceiveInput{
			Cursor: cursor, Limit: 50, Wait: appagentmsg.MaxWait, EndpointID: s.EndpointID(),
		})
		if err != nil {
			if ctx.Err() == nil {
				failures++
				s.log.Warn("reading the mailbox failed", "error", err, "failures", failures)
				sleep(ctx, backoff(failures, 250*time.Millisecond, s.cfg.MaxBackoff))
			}
			continue
		}
		failures = 0
		for _, m := range page.Messages {
			relayID := m.ID
			ack := func() { s.acks.push(relayID) }
			result := s.mailbox.add(m, "relay", ack)
			for ; result == full; result = s.mailbox.add(m, "relay", ack) {
				if !sleep(ctx, fullPoll) {
					return
				}
			}
			if result == handled {
				ack()
			}
			cursor = m.Seq
		}
	}
}
