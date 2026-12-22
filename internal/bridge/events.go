package bridge

import (
	"net"
	"sync"
	"time"

	"github.com/kanbanos/platform/internal/shared/udswire"
)

const (
	handshakeTimeout = 5 * time.Second
	// eventReadTimeout is the longest silence from KanbanOS on an event push;
	// KanbanOS pings every 15 seconds.
	eventReadTimeout = 45 * time.Second
)

// listener is the client connection that receives a subscription's events.
type listener struct {
	client *client
	secret string

	mu sync.Mutex
	// waiting holds, by delivery id, the connection KanbanOS expects the
	// acknowledgement on.
	waiting map[string]*udswire.Conn
}

// listen makes the client the receiver of a subscription's events.
func (s *Server) listen(c *client, f Frame) error {
	if f.SubscriptionID == "" || f.Secret == "" {
		return &requestError{CodeValidation, "subscription_id and secret are required"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listeners[f.SubscriptionID] = &listener{client: c, secret: f.Secret, waiting: map[string]*udswire.Conn{}}
	return nil
}

// forget drops the subscriptions of a client that went away.
func (s *Server) forget(c *client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for subscription, l := range s.listeners {
		if l.client == c {
			delete(s.listeners, subscription)
		}
	}
}

func (s *Server) listenerOf(subscription string) *listener {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listeners[subscription]
}

// serveEventPush handles a connection made by KanbanOS: after the handshake it
// passes events on, and acknowledges each when the client has. Without a
// client nothing is acknowledged, so KanbanOS sends the events again later.
func (s *Server) serveEventPush(nc net.Conn) {
	uc := udswire.NewConn(nc)
	_, subscription, err := udswire.Accept(uc, func(channel, subject string) string {
		if l := s.listenerOf(subject); l != nil && channel == udswire.ChannelEvents {
			return l.secret
		}
		return ""
	}, handshakeTimeout)
	if err != nil {
		s.log.Debug("refused an event push", "error", err)
		return
	}
	for {
		_ = nc.SetReadDeadline(time.Now().Add(eventReadTimeout))
		f, err := uc.Read(udswire.MaxFrame)
		if err != nil {
			return
		}
		switch f.Type {
		case udswire.TypeEvent:
			l := s.listenerOf(subscription)
			if l == nil || !l.forward(uc, subscription, f) {
				return
			}
		case udswire.TypePing:
			// Without a listener, end the connection so that KanbanOS shows
			// the subscription as not connected.
			if s.listenerOf(subscription) == nil || uc.Write(udswire.Frame{Type: udswire.TypePong}, s.cfg.WriteTimeout) != nil {
				return
			}
		case udswire.TypeError:
			return
		}
	}
}

// forward passes an event to the client. An event that comes again after a
// reconnect while the client still works on it is not repeated.
func (l *listener) forward(uc *udswire.Conn, subscription string, f udswire.Frame) bool {
	l.mu.Lock()
	_, working := l.waiting[f.ID]
	l.waiting[f.ID] = uc
	l.mu.Unlock()
	if working {
		return true
	}
	return l.client.conn.Write(Frame{
		Op: OpEvent, SubscriptionID: subscription,
		Delivery: &EventDelivery{ID: f.ID, Event: f.Event, PayloadOmitted: f.PayloadOmitted},
	}, l.client.s.cfg.WriteTimeout) == nil
}

// ackEvent passes a client's acknowledgement on. False means that KanbanOS did
// not get it and will send the event again.
func (s *Server) ackEvent(c *client, deliveryID string) bool {
	s.mu.Lock()
	var mine []*listener
	for _, l := range s.listeners {
		if l.client == c {
			mine = append(mine, l)
		}
	}
	s.mu.Unlock()
	for _, l := range mine {
		l.mu.Lock()
		uc, ok := l.waiting[deliveryID]
		delete(l.waiting, deliveryID)
		l.mu.Unlock()
		if ok {
			return uc.Write(udswire.Frame{Type: udswire.TypeAck, ID: deliveryID}, s.cfg.WriteTimeout) == nil
		}
	}
	return false
}
