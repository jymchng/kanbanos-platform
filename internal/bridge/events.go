package bridge

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"time"

	"github.com/kanbanos/platform/internal/shared/udswire"
)

// eventReadTimeout is the longest silence from KanbanOS on an event push;
// KanbanOS pings every 15 seconds.
const eventReadTimeout = 45 * time.Second

// serveEventPush completes the udswire handshake of an event push and hands
// the events to the local client that registered the subscription. first is
// the hello frame already read from br.
func (s *Server) serveEventPush(ctx context.Context, nc net.Conn, br *bufio.Reader, first []byte) {
	replay := &replayConn{Conn: nc, r: io.MultiReader(bytes.NewReader(append(append([]byte{}, first...), '\n')), br)}
	uc := udswire.NewConn(replay)
	secretFor := func(channel, subject string) string {
		if channel != udswire.ChannelEvents {
			return ""
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.listeners[subject]; !ok {
			return ""
		}
		return s.secrets[subject]
	}
	channel, subject, err := udswire.Accept(uc, secretFor, s.cfg.HandshakeTimeout)
	if err != nil {
		s.log.Debug("refused an event push", "error", err)
		return
	}
	if channel != udswire.ChannelEvents {
		return
	}
	s.forwardEvents(ctx, nc, uc, subject)
}

// forwardEvents passes deliveries on and acknowledges them only after the
// local client did. Without a client nothing is acknowledged, so KanbanOS
// delivers the events again later.
func (s *Server) forwardEvents(ctx context.Context, nc net.Conn, uc *udswire.Conn, subscription string) {
	for {
		_ = nc.SetReadDeadline(time.Now().Add(eventReadTimeout))
		f, err := uc.Read(udswire.MaxFrame)
		if err != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		default:
		}
		switch f.Type {
		case udswire.TypeEvent:
			if !s.forwardOne(ctx, uc, subscription, f) {
				return
			}
		case udswire.TypePing:
			if err := uc.Write(udswire.Frame{Type: udswire.TypePong}, s.cfg.WriteTimeout); err != nil {
				return
			}
		case udswire.TypeError:
			return
		default:
			return
		}
	}
}

// forwardOne hands one delivery to the listening client and waits for its
// ack. It reports whether the connection can continue.
func (s *Server) forwardOne(ctx context.Context, uc *udswire.Conn, subscription string, f udswire.Frame) bool {
	s.mu.Lock()
	listener := s.listeners[subscription]
	s.mu.Unlock()
	if listener == nil {
		return false
	}
	acked := make(chan struct{})
	listener.mu.Lock()
	listener.waiting[f.ID] = acked
	listener.mu.Unlock()

	delivery := &EventDelivery{ID: f.ID, Event: f.Event, PayloadOmitted: f.PayloadOmitted}
	if err := listener.conn.Write(Frame{Op: OpEvent, SubscriptionID: subscription, Delivery: delivery}, s.cfg.WriteTimeout); err != nil {
		listener.mu.Lock()
		delete(listener.waiting, f.ID)
		listener.mu.Unlock()
		return false
	}
	timer := time.NewTimer(s.cfg.AckTimeout)
	defer timer.Stop()
	select {
	case <-acked:
	case <-timer.C:
		listener.mu.Lock()
		delete(listener.waiting, f.ID)
		listener.mu.Unlock()
		return false
	case <-ctx.Done():
		return false
	}
	return uc.Write(udswire.Frame{Type: udswire.TypeAck, ID: f.ID}, s.cfg.WriteTimeout) == nil
}
