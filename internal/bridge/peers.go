package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
	"github.com/kanbanos/platform/internal/shared/agentsocket"
)

const (
	// lookupAge is how long an endpoint lookup is reused.
	lookupAge = 3 * time.Second
	// linkAge is when the caller replaces a connection, and peerAge when the
	// receiver stops accepting messages on it: the ticket is checked again, so
	// a revoked permission does not outlive it by much.
	linkAge = 4 * time.Minute
	peerAge = 5 * time.Minute
	// pingInterval keeps a connection alive; silence for three ends it.
	pingInterval = 15 * time.Second
	// dialPause is how long a peer that could not be reached is left alone.
	dialPause = 10 * time.Second
	// maxPeers is the page size of endpoint lookups.
	maxPeers = 100
)

type lookup struct {
	peers []dmsg.Endpoint
	at    time.Time
}

// endpoints looks up live endpoints, reusing a recent answer. While KanbanOS
// cannot be reached an old answer is better than none: an open connection to
// the peer still works.
func (s *Server) endpoints(ctx context.Context, f dmsg.EndpointFilter) ([]dmsg.Endpoint, error) {
	s.mu.Lock()
	known, ok := s.lookups[f]
	s.mu.Unlock()
	if ok && time.Since(known.at) < lookupAge {
		return known.peers, nil
	}
	reqCtx, cancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
	defer cancel()
	peers, err := s.cfg.Client.Endpoints(reqCtx, f, maxPeers)
	if err != nil {
		if ok && Retryable(err) {
			return known.peers, nil
		}
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.lookups) >= 1000 {
		clear(s.lookups)
	}
	s.lookups[f] = lookup{peers: peers, at: time.Now()}
	return peers, nil
}

// resolve turns a local target into a server target, and into the endpoint for
// direct delivery when there is one.
func (s *Server) resolve(ctx context.Context, t Target) (appagentmsg.Target, *dmsg.Endpoint, error) {
	to := appagentmsg.Target{IdentityID: t.IdentityID, EndpointID: t.EndpointID, Topic: t.Topic}
	var filter dmsg.EndpointFilter
	switch {
	case t.Username != "":
		if to != (appagentmsg.Target{}) {
			return to, nil, &requestError{CodeValidation, "to must name exactly one of identity_id, username, endpoint_id and topic"}
		}
		filter.Username = t.Username
	case t.IdentityID != "":
		filter.IdentityID = t.IdentityID
	case t.EndpointID != "":
		filter.HostID, filter.Kind = s.cfg.HostID, dmsg.EndpointUDS
	default:
		return to, nil, nil
	}
	peers, err := s.endpoints(ctx, filter)
	if err != nil {
		if t.Username != "" {
			return to, nil, err
		}
		return to, nil, nil // the relay does not need the lookup
	}
	if t.Username != "" {
		if len(peers) == 0 {
			return to, nil, &requestError{CodeNotFound, "no live endpoint has this username; use identity_id to leave a message"}
		}
		to.IdentityID = peers[0].IdentityID
	}
	for i := range peers {
		p := &peers[i]
		// A message to an identity is for all its sessions, so it goes direct
		// only when there is exactly one.
		if t.EndpointID != "" && p.ID != t.EndpointID || t.EndpointID == "" && len(peers) != 1 {
			continue
		}
		if p.Kind == dmsg.EndpointUDS && p.HostID == s.cfg.HostID && p.ID != s.EndpointID() {
			return to, p, nil
		}
	}
	return to, nil, nil
}

// link is an open connection to a peer bridge, used to deliver to it.
type link struct {
	s      *Server
	peer   string
	conn   *Conn
	opened time.Time

	mu      sync.Mutex
	closed  bool
	retired bool // replaced by a newer connection; closes when nothing is pending
	pending map[string]*pendingDirect
}

// pendingDirect is a message the peer has not confirmed as delivered.
type pendingDirect struct {
	*outgoing
	accepted bool
	answer   chan error
}

// slot serializes connecting to one peer.
type slot struct {
	mu      sync.Mutex
	link    *link
	pauseTo time.Time
}

var errPeerPaused = errors.New("the peer could not be reached a moment ago")

// linkTo returns an open connection to the peer, connecting if necessary.
func (s *Server) linkTo(ctx context.Context, peer dmsg.Endpoint) (*link, error) {
	s.mu.Lock()
	sl := s.slots[peer.ID]
	if sl == nil {
		sl = &slot{}
		s.slots[peer.ID] = sl
	}
	s.mu.Unlock()
	sl.mu.Lock()
	defer sl.mu.Unlock()
	if l := sl.link; l != nil && l.usable() {
		return l, nil
	}
	if time.Now().Before(sl.pauseTo) {
		return nil, errPeerPaused
	}
	l, err := s.connect(ctx, peer)
	if err != nil {
		sl.pauseTo = time.Now().Add(dialPause)
		return nil, err
	}
	if sl.link != nil {
		sl.link.retire()
	}
	sl.link = l
	return l, nil
}

// connect dials a published address. The address is untrusted: agentsocket
// accepts only a socket in an allowed directory, owned and served by an
// allowed user, and connects to exactly the file it checked.
func (s *Server) connect(ctx context.Context, peer dmsg.Endpoint) (*link, error) {
	policy, err := agentsocket.New(append([]string{filepath.Dir(s.cfg.SocketPath)}, s.cfg.PeerDirs...), s.cfg.AllowUIDs)
	if err != nil {
		return nil, fmt.Errorf("peer directories: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
	defer cancel()
	nc, err := policy.Dial(ctx, peer.Address)
	if err != nil {
		return nil, fmt.Errorf("connect to the peer: %w", err)
	}
	ticket, err := s.cfg.Client.IssueTicket(ctx, peer.ID)
	if err != nil {
		_ = nc.Close()
		return nil, fmt.Errorf("get a ticket: %w", err)
	}
	c := NewConn(nc)
	err = c.Write(Frame{ID: "open", Op: OpOpen, EndpointID: peer.ID, Ticket: ticket.Ticket}, s.cfg.WriteTimeout)
	if err == nil {
		_ = nc.SetReadDeadline(time.Now().Add(s.cfg.RequestTimeout))
		var answer Frame
		if answer, err = c.Read(MaxFrame); err == nil {
			err = answer.failure()
		}
	}
	if err != nil {
		_ = nc.Close()
		return nil, fmt.Errorf("open the peer connection: %w", err)
	}
	l := &link{s: s, peer: peer.ID, conn: c, opened: time.Now(), pending: map[string]*pendingDirect{}}
	s.links.Add(1)
	go l.read()
	return l, nil
}

// failure returns the error of a refused request.
func (f Frame) failure() error {
	if f.OK != nil && *f.OK {
		return nil
	}
	if f.Error != nil {
		return &requestError{f.Error.Code, f.Error.Message}
	}
	return errors.New("malformed answer")
}

func (l *link) usable() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.closed && !l.retired && time.Since(l.opened) < linkAge
}

// retire lets the pending messages finish and then closes the connection.
func (l *link) retire() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.retired = true
	l.closeIfDoneLocked()
}

func (l *link) closeIfDoneLocked() {
	if l.retired && len(l.pending) == 0 {
		_ = l.conn.NetConn().Close()
	}
}

// read handles what the peer sends until the connection ends. Messages the
// peer accepted but never confirmed then go through KanbanOS.
func (l *link) read() {
	defer l.s.links.Done()
	stop := context.AfterFunc(l.s.linkCtx, func() { _ = l.conn.NetConn().Close() })
	defer stop()
	done := make(chan struct{})
	go l.keepAlive(done)
	for {
		_ = l.conn.NetConn().SetReadDeadline(time.Now().Add(3 * pingInterval))
		f, err := l.conn.Read(MaxFrame)
		if err != nil {
			break
		}
		switch f.Op {
		case OpDeliver:
			l.answered(f)
		case OpDelivered:
			l.confirmed(f.MessageID)
		}
	}
	close(done)
	_ = l.conn.NetConn().Close()
	l.mu.Lock()
	l.closed = true
	pending := l.pending
	l.pending = nil
	l.mu.Unlock()
	for _, p := range pending {
		if p.accepted {
			l.s.outbox.push(p.outgoing)
		} else {
			p.answer <- errors.New("the peer closed the connection")
		}
	}
}

func (l *link) keepAlive(done <-chan struct{}) {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case now := <-ticker.C:
			l.mu.Lock()
			for messageID, p := range l.pending {
				if p.accepted && now.After(p.expires) {
					delete(l.pending, messageID)
					l.s.release()
				}
			}
			l.closeIfDoneLocked()
			l.mu.Unlock()
			if l.conn.Write(Frame{Op: OpPing}, l.s.cfg.WriteTimeout) != nil {
				_ = l.conn.NetConn().Close()
			}
		}
	}
}

// answered handles the peer's answer to a deliver request.
func (l *link) answered(f Frame) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.pending[f.ID]
	if p == nil || p.accepted {
		return
	}
	err := f.failure()
	if err == nil {
		p.accepted = true
	} else {
		delete(l.pending, f.ID)
		l.closeIfDoneLocked()
	}
	p.answer <- err
}

func (l *link) confirmed(messageID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if p := l.pending[messageID]; p != nil {
		if !p.accepted { // the agent was faster than the peer's answer
			p.accepted = true
			p.answer <- nil
		}
		delete(l.pending, messageID)
		l.s.release()
		l.closeIfDoneLocked()
	}
}

// deliver hands a message to the peer. The caller must hold a reservation. On
// success the link owns the message and the reservation; after an error the
// caller still does.
func (l *link) deliver(messageID string, m *outgoing) error {
	raw, err := encodeJSON(DirectMessage{
		ID: messageID, Kind: m.in.Kind, Body: m.in.Body, ReplyTo: m.in.ReplyTo,
		CorrelationID: m.in.CorrelationID, TTLSeconds: m.in.TTLSeconds, CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		return err
	}
	p := &pendingDirect{outgoing: m, answer: make(chan error, 1)}
	l.mu.Lock()
	if l.closed || l.retired {
		l.mu.Unlock()
		return errors.New("the peer connection is closed")
	}
	l.pending[messageID] = p
	l.mu.Unlock()
	if err := l.conn.Write(Frame{ID: messageID, Op: OpDeliver, Message: json.RawMessage(raw)}, l.s.cfg.WriteTimeout); err != nil {
		_ = l.conn.NetConn().Close() // the stream may hold half a frame
	}
	timer := time.NewTimer(l.s.cfg.WriteTimeout)
	defer timer.Stop()
	select {
	case err := <-p.answer:
		return err
	case <-timer.C:
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case err := <-p.answer: // it arrived just now
		return err
	default:
	}
	delete(l.pending, messageID)
	return errors.New("the peer did not answer in time")
}

// deliverDirect sends a message straight to a peer on this host.
func (s *Server) deliverDirect(ctx context.Context, peer dmsg.Endpoint, messageID string, m *outgoing) error {
	l, err := s.linkTo(ctx, peer)
	if err != nil {
		return err
	}
	if err := l.deliver(messageID, m); err != nil {
		var refused *requestError
		if errors.As(err, &refused) && refused.code == CodeExpired {
			l.retire()
		}
		return err
	}
	s.directSends.Add(1)
	return nil
}
