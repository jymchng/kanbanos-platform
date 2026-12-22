package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/udswire"
)

const (
	// DefaultLease is the endpoint lease; it is renewed at a third of it.
	DefaultLease = 60 * time.Second
	// DefaultHandshakeTimeout bounds the event-push handshake.
	DefaultHandshakeTimeout = 5 * time.Second
	// DefaultWriteTimeout bounds one local frame write.
	DefaultWriteTimeout = 10 * time.Second
	// DefaultDialTimeout bounds a direct connection to a peer bridge.
	DefaultDialTimeout = 2 * time.Second
	// DefaultAckTimeout is how long an event waits for its local client.
	DefaultAckTimeout = 30 * time.Second
	// readWait is the long poll of the server mailbox.
	readWait = 30 * time.Second
	// maxPeers is the page size of endpoint lookups.
	maxPeers = 100
)

// Config is what a bridge needs to run.
type Config struct {
	Client *Client
	Logger *slog.Logger

	// Username names the identity for the default socket path; it is read
	// from KanbanOS when empty.
	Username string
	// HostID groups endpoints on one machine. Defaults to the host name.
	HostID string
	// Session distinguishes bridges of one identity on one host.
	Session string
	// SocketPath overrides the default
	// $XDG_RUNTIME_DIR/kanbanos/<username>-<session>.sock.
	SocketPath string
	// AllowUIDs lists further users whose processes may connect.
	AllowUIDs []uint32
	// Capabilities are published with the endpoint.
	Capabilities []string
	// Lease is the endpoint lease.
	Lease time.Duration
	// QueueLimit bounds the messages held for local clients.
	QueueLimit int

	HandshakeTimeout time.Duration
	WriteTimeout     time.Duration
	DialTimeout      time.Duration
	AckTimeout       time.Duration
}

func (c *Config) setDefaults() {
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.HostID == "" {
		c.HostID = DefaultHostID()
	}
	if c.Session == "" {
		c.Session = "default"
	}
	if len(c.Capabilities) == 0 {
		c.Capabilities = []string{"bridge"}
	}
	if c.Lease == 0 {
		c.Lease = DefaultLease
	}
	if c.QueueLimit == 0 {
		c.QueueLimit = DefaultQueueLimit
	}
	if c.HandshakeTimeout == 0 {
		c.HandshakeTimeout = DefaultHandshakeTimeout
	}
	if c.WriteTimeout == 0 {
		c.WriteTimeout = DefaultWriteTimeout
	}
	if c.DialTimeout == 0 {
		c.DialTimeout = DefaultDialTimeout
	}
	if c.AckTimeout == 0 {
		c.AckTimeout = DefaultAckTimeout
	}
}

// Server is one bridge.
type Server struct {
	cfg      Config
	log      *slog.Logger
	mailbox  *mailbox
	ln       net.Listener
	endpoint string

	mu        sync.Mutex
	conns     map[*localConn]struct{}
	listeners map[string]*localConn
	secrets   map[string]string

	outbound chan appagentmsg.SendInput

	directSends atomic.Int64
	relaySends  atomic.Int64
	acks        chan string
}

// NewServer builds a bridge.
func NewServer(cfg Config) *Server {
	cfg.setDefaults()
	return &Server{
		cfg: cfg, log: cfg.Logger, mailbox: newMailbox(cfg.QueueLimit),
		conns: map[*localConn]struct{}{}, listeners: map[string]*localConn{}, secrets: map[string]string{},
		outbound: make(chan appagentmsg.SendInput, cfg.QueueLimit),
		acks:     make(chan string, 256),
	}
}

// SocketPath is the socket the bridge listens on, valid after Run has started.
func (s *Server) SocketPath() string { return s.cfg.SocketPath }

// EndpointID is the published endpoint, valid after Run has started.
func (s *Server) EndpointID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.endpoint
}

// DirectSends and RelayedSends count how messages left this bridge.
func (s *Server) DirectSends() int64  { return s.directSends.Load() }
func (s *Server) RelayedSends() int64 { return s.relaySends.Load() }

// Run serves until ctx is cancelled, then withdraws the endpoint and removes
// the socket.
func (s *Server) Run(ctx context.Context) error {
	if s.cfg.Client == nil {
		return errors.New("a KanbanOS client is required")
	}
	if err := s.prepare(ctx); err != nil {
		return err
	}
	ln, err := Listen(s.cfg.SocketPath)
	if err != nil {
		return err
	}
	s.ln = ln
	defer RemoveSocket(s.cfg.SocketPath)

	if err := s.register(ctx); err != nil {
		_ = ln.Close()
		return err
	}
	s.log.Info("bridge listening", "socket", s.cfg.SocketPath, "endpoint", s.endpoint, "host_id", s.cfg.HostID, "session", s.cfg.Session)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopListener := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stopListener()
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); s.heartbeat(ctx) }()
	go func() { defer wg.Done(); s.receiveLoop(ctx) }()
	go func() { defer wg.Done(); s.ackLoop(ctx) }()
	wg.Add(1)
	go func() { defer wg.Done(); s.outboundLoop(ctx) }()

	for {
		nc, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			s.log.Warn("accept failed", "error", err)
			continue
		}
		go s.handleConn(ctx, nc)
	}
	cancel()
	_ = ln.Close()
	s.closeConns()
	wg.Wait()
	s.withdraw()
	return nil
}

// prepare resolves the identity name and the socket path.
func (s *Server) prepare(ctx context.Context) error {
	if s.cfg.Username == "" {
		identityID, err := s.cfg.Client.Me(ctx)
		if err != nil {
			return fmt.Errorf("read the caller identity: %w", err)
		}
		identity, err := s.cfg.Client.Identity(ctx, identityID)
		if err != nil {
			return fmt.Errorf("read the caller name: %w", err)
		}
		s.cfg.Username = identity.Username
	}
	if s.cfg.SocketPath == "" {
		path, err := DefaultSocketPath(s.cfg.Username, s.cfg.Session)
		if err != nil {
			return err
		}
		s.cfg.SocketPath = path
	}
	return nil
}

// register publishes the endpoint, retrying while the server is unreachable.
func (s *Server) register(ctx context.Context) error {
	failures := 0
	for {
		ep, err := s.cfg.Client.PublishEndpoint(ctx, s.publishInput())
		if err == nil {
			s.mu.Lock()
			s.endpoint = ep.ID
			s.mu.Unlock()
			return nil
		}
		if !Retryable(err) || ctx.Err() != nil {
			return fmt.Errorf("publish the endpoint: %w", err)
		}
		failures++
		s.log.Warn("publishing the endpoint failed; retrying", "error", err, "failures", failures)
		if !sleep(ctx, backoff(failures, 250*time.Millisecond, 10*time.Second)) {
			return ctx.Err()
		}
	}
}

func (s *Server) publishInput() appagentmsg.PublishInput {
	return appagentmsg.PublishInput{
		Kind: dmsg.EndpointUDS, Address: s.cfg.SocketPath, HostID: s.cfg.HostID,
		SessionLabel: s.cfg.Session, Capabilities: s.cfg.Capabilities,
		LeaseSeconds: int(s.cfg.Lease.Seconds()),
	}
}

// heartbeat renews the endpoint lease and recreates the endpoint after it
// expired or the server restarted.
func (s *Server) heartbeat(ctx context.Context) {
	ticker := time.NewTicker(s.cfg.Lease / 3)
	defer ticker.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		reqCtx, cancel := context.WithTimeout(ctx, s.cfg.WriteTimeout)
		ep, err := s.cfg.Client.PublishEndpoint(reqCtx, s.publishInput())
		cancel()
		if err != nil {
			failures++
			s.log.Warn("renewing the endpoint failed", "error", err, "failures", failures)
			if !sleep(ctx, backoff(failures, 250*time.Millisecond, 30*time.Second)) {
				return
			}
			continue
		}
		failures = 0
		s.mu.Lock()
		s.endpoint = ep.ID
		s.mu.Unlock()
	}
}

// withdraw removes the endpoint at shutdown, with a bounded wait.
func (s *Server) withdraw() {
	s.mu.Lock()
	endpoint := s.endpoint
	s.mu.Unlock()
	if endpoint == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for attempt := 1; ; attempt++ {
		if err := s.cfg.Client.WithdrawEndpoint(ctx, endpoint); err == nil || !Retryable(err) || ctx.Err() != nil {
			if err != nil {
				s.log.Warn("withdrawing the endpoint failed", "error", err)
			}
			return
		}
		if !sleep(ctx, backoff(attempt, 100*time.Millisecond, time.Second)) {
			return
		}
	}
}

// receiveLoop keeps the local mailbox fed from the server, in order, with a
// cursor that only moves after a message is queued.
func (s *Server) receiveLoop(ctx context.Context) {
	var cursor int64
	var pending []dmsg.Message
	failures := 0
	for ctx.Err() == nil {
		if len(pending) == 0 {
			if !s.mailbox.hasRoom() {
				if !sleep(ctx, 200*time.Millisecond) {
					return
				}
				continue
			}
			page, err := s.cfg.Client.Receive(ctx, appagentmsg.ReceiveInput{
				Cursor: cursor, Limit: 50, Wait: readWait, EndpointID: s.endpointID(),
			})
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				failures++
				s.log.Warn("reading the mailbox failed", "error", err, "failures", failures)
				if !sleep(ctx, backoff(failures, 250*time.Millisecond, 30*time.Second)) {
					return
				}
				continue
			}
			failures = 0
			pending = page.Messages
			continue
		}
		if !s.mailbox.hasRoom() {
			if !sleep(ctx, 200*time.Millisecond) {
				return
			}
			continue
		}
		m := pending[0]
		if _, _, full := s.mailbox.add(m, "relay"); full {
			// A direct delivery took the last slot; keep the message and
			// its cursor, so it is neither lost nor read twice.
			if !sleep(ctx, 100*time.Millisecond) {
				return
			}
			continue
		}
		pending = pending[1:]
		if m.Seq > cursor {
			cursor = m.Seq
		}
	}
}

// ackLoop confirms handled messages to the server, retrying until it works or
// the bridge stops (then the server delivers them again later).
func (s *Server) ackLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case messageID := <-s.acks:
			s.ackWithRetry(ctx, messageID)
		}
	}
}

func (s *Server) ackWithRetry(ctx context.Context, messageID string) {
	for attempt := 1; ; attempt++ {
		reqCtx, cancel := context.WithTimeout(ctx, s.cfg.WriteTimeout)
		_, err := s.cfg.Client.Ack(reqCtx, messageID)
		cancel()
		if err == nil || ctx.Err() != nil {
			return
		}
		if !Retryable(err) {
			s.log.Debug("acknowledging a message was refused", "message", messageID, "error", err)
			return
		}
		if !sleep(ctx, backoff(attempt, 250*time.Millisecond, 30*time.Second)) {
			return
		}
	}
}

func (s *Server) endpointID() string { return s.EndpointID() }

// closeConns ends every local connection.
func (s *Server) closeConns() {
	s.mu.Lock()
	conns := make([]*localConn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.conn.NetConn().Close()
	}
}

// handleConn reads the first frame and dispatches to the local protocol or to
// an event push from KanbanOS.
func (s *Server) handleConn(ctx context.Context, nc net.Conn) {
	defer func() { _ = nc.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		_ = nc.SetReadDeadline(deadline)
	}
	uid, err := peerUID(nc)
	if err != nil {
		s.log.Debug("refused a connection without peer credentials", "error", err)
		return
	}
	if !s.uidAllowed(uid) {
		s.log.Warn("refused a connection from another user", "uid", uid)
		return
	}
	c := NewConn(nc)
	stop := context.AfterFunc(ctx, func() { _ = nc.Close() })
	defer stop()
	_ = nc.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := readLine(c.r, MaxFrame)
	if err != nil {
		return
	}
	var probe struct {
		V    int    `json:"v"`
		Type string `json:"type"`
		Op   string `json:"op"`
	}
	if json.Unmarshal(line, &probe) != nil || probe.V != ProtocolVersion {
		_ = c.ReplyError(Frame{}, CodeInvalidRequest, "unsupported frame", s.cfg.WriteTimeout)
		return
	}
	_ = nc.SetReadDeadline(time.Time{})
	if probe.Type == udswire.TypeHello {
		s.serveEventPush(ctx, nc, c.r, line)
		return
	}
	var first Frame
	if err := json.Unmarshal(line, &first); err != nil || probe.Op == "" {
		_ = c.ReplyError(Frame{}, CodeInvalidRequest, "the first frame must be a request with an op", s.cfg.WriteTimeout)
		return
	}
	s.serveLocal(ctx, c, first)
}

// uidAllowed reports whether a local process may connect.
func (s *Server) uidAllowed(uid uint32) bool {
	if uid == uint32(os.Getuid()) {
		return true
	}
	for _, allowed := range s.cfg.AllowUIDs {
		if uid == allowed {
			return true
		}
	}
	return false
}

// localConn is one client connection.
type localConn struct {
	conn   *Conn
	server *Server

	mu      sync.Mutex
	waiting map[string]chan struct{} // event delivery id -> local ack
}

// serveLocal handles requests until the client goes away.
func (s *Server) serveLocal(ctx context.Context, c *Conn, first Frame) {
	lc := &localConn{conn: c, server: s, waiting: map[string]chan struct{}{}}
	s.mu.Lock()
	s.conns[lc] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.conns, lc)
		for subscription, listener := range s.listeners {
			if listener == lc {
				delete(s.listeners, subscription)
				delete(s.secrets, subscription)
			}
		}
		s.mu.Unlock()
	}()

	frame := first
	for {
		if ctx.Err() != nil {
			return
		}
		if err := s.handleLocalFrame(ctx, lc, frame); err != nil {
			_ = c.ReplyError(frame, CodeInvalidRequest, err.Error(), s.cfg.WriteTimeout)
		}
		next, err := c.Read(MaxFrame)
		if err != nil {
			return
		}
		frame = next
	}
}

// handleLocalFrame dispatches one request.
func (s *Server) handleLocalFrame(ctx context.Context, c *localConn, f Frame) error {
	switch f.Op {
	case OpPing:
		return c.conn.Reply(f, map[string]any{
			"pong": true, "endpoint_id": s.endpointID(), "host_id": s.cfg.HostID,
			"direct_sends": s.DirectSends(), "relayed_sends": s.RelayedSends(), "queued": s.mailbox.size(),
		}, s.cfg.WriteTimeout)
	case OpSend:
		return s.opSend(ctx, c, f)
	case OpReceive:
		return s.opReceive(ctx, c, f)
	case OpAck:
		return s.opAck(c, f)
	case OpPeers:
		return s.opPeers(ctx, c, f)
	case OpListen:
		return s.opListen(c, f)
	case OpDeliver:
		return s.opDeliver(ctx, c, f)
	default:
		return fmt.Errorf("unknown op %q", f.Op)
	}
}

// opSend routes a message: directly to a peer bridge on this host when it can,
// else through the server. A server outage queues the message locally with a
// bounded queue; a full queue is an error to the caller.
func (s *Server) opSend(ctx context.Context, c *localConn, f Frame) error {
	if f.To == nil {
		return c.conn.ReplyError(f, CodeValidation, "to is required", s.cfg.WriteTimeout)
	}
	body, err := compactBody(f.Body)
	if err != nil {
		return c.conn.ReplyError(f, CodeValidation, err.Error(), s.cfg.WriteTimeout)
	}
	kind := dmsg.MessageKind(f.Kind)
	if !kind.Valid() {
		return c.conn.ReplyError(f, CodeValidation, "kind must be request, reply or event", s.cfg.WriteTimeout)
	}
	messageID := id.NewID()
	idempotency := f.IdempotencyKey
	if idempotency == "" {
		idempotency = messageID
	}
	dm := DirectMessage{
		ID: messageID, Kind: kind, Body: body, ReplyTo: f.ReplyTo, CorrelationID: f.CorrelationID,
		TaskID: f.TaskID, IdempotencyKey: idempotency, CreatedAt: time.Now().UTC(),
	}

	target, resolved, err := s.resolveTarget(ctx, *f.To)
	if err != nil {
		return c.conn.ReplyError(f, CodeNotFound, err.Error(), s.cfg.WriteTimeout)
	}
	if peer := s.directPeer(ctx, target, resolved); peer != nil {
		if err := s.deliverDirect(ctx, *peer, dm); err == nil {
			s.directSends.Add(1)
			return c.conn.Reply(f, map[string]any{"id": messageID, "path": "direct", "recipients": 1}, s.cfg.WriteTimeout)
		} else {
			s.log.Info("direct delivery failed; using the relay", "endpoint", peer.ID, "error", err)
		}
	}

	in := appagentmsg.SendInput{
		To:   appagentmsg.Target{IdentityID: target.IdentityID, EndpointID: target.EndpointID, Topic: target.Topic},
		Kind: kind, ReplyTo: f.ReplyTo, CorrelationID: f.CorrelationID, TaskID: f.TaskID,
		Body: body, TTLSeconds: f.TTLSeconds, IdempotencyKey: idempotency,
	}
	reqCtx, cancel := context.WithTimeout(ctx, s.cfg.WriteTimeout)
	receipt, err := s.cfg.Client.Send(reqCtx, in)
	cancel()
	if err == nil {
		s.relaySends.Add(1)
		return c.conn.Reply(f, map[string]any{"id": receipt.ID, "path": "relay", "recipients": receipt.Recipients, "skipped": receipt.Skipped, "duplicate": receipt.Duplicate}, s.cfg.WriteTimeout)
	}
	if !Retryable(err) {
		code, message := errorCode(err)
		return c.conn.ReplyError(f, code, message, s.cfg.WriteTimeout)
	}
	if err := s.enqueueOutbound(in); err != nil {
		return c.conn.ReplyError(f, CodeQueueFull, "the server is unreachable and the local send queue is full", s.cfg.WriteTimeout)
	}
	s.relaySends.Add(1)
	return c.conn.Reply(f, map[string]any{"id": messageID, "path": "relay", "queued": true}, s.cfg.WriteTimeout)
}

// resolveTarget fills in the identity behind a username.
func (s *Server) resolveTarget(ctx context.Context, t Target) (appagentmsg.Target, []dmsg.Endpoint, error) {
	set := 0
	for _, v := range []string{t.IdentityID, t.EndpointID, t.Topic, t.Username} {
		if v != "" {
			set++
		}
	}
	if set != 1 {
		return appagentmsg.Target{}, nil, errors.New("to must name exactly one of identity_id, username, endpoint_id and topic")
	}
	switch {
	case t.Topic != "":
		return appagentmsg.Target{Topic: t.Topic}, nil, nil
	case t.EndpointID != "":
		return appagentmsg.Target{EndpointID: t.EndpointID}, nil, nil
	case t.IdentityID != "":
		peers, err := s.cfg.Client.Endpoints(ctx, dmsg.EndpointFilter{IdentityID: t.IdentityID, HostID: s.cfg.HostID, Kind: dmsg.EndpointUDS}, maxPeers)
		if err != nil {
			// The relay does not need the endpoint lookup; a server outage
			// only costs the direct path.
			s.log.Debug("looking up direct peer endpoints failed", "error", err)
			peers = nil
		}
		return appagentmsg.Target{IdentityID: t.IdentityID}, peers, nil
	default:
		peers, err := s.cfg.Client.Endpoints(ctx, dmsg.EndpointFilter{Username: t.Username, HostID: s.cfg.HostID, Kind: dmsg.EndpointUDS}, maxPeers)
		if err != nil {
			return appagentmsg.Target{}, nil, err
		}
		if len(peers) == 0 {
			return appagentmsg.Target{}, nil, fmt.Errorf("no live endpoint for %q on this host; address the identity by id to reach it through the relay", t.Username)
		}
		return appagentmsg.Target{IdentityID: peers[0].IdentityID}, peers, nil
	}
}

// directPeer picks a live socket endpoint of the recipient on this host.
func (s *Server) directPeer(ctx context.Context, target appagentmsg.Target, resolved []dmsg.Endpoint) *dmsg.Endpoint {
	peers := resolved
	if target.EndpointID != "" {
		var err error
		peers, err = s.cfg.Client.Endpoints(ctx, dmsg.EndpointFilter{HostID: s.cfg.HostID, Kind: dmsg.EndpointUDS}, maxPeers)
		if err != nil {
			return nil
		}
	}
	for i := range peers {
		peer := &peers[i]
		if peer.Kind != dmsg.EndpointUDS || peer.HostID != s.cfg.HostID {
			continue
		}
		if target.EndpointID != "" && peer.ID != target.EndpointID {
			continue
		}
		if target.IdentityID != "" && peer.IdentityID != target.IdentityID {
			continue
		}
		return peer
	}
	return nil
}

// deliverDirect hands a message to a peer bridge on this host.
func (s *Server) deliverDirect(ctx context.Context, peer dmsg.Endpoint, dm DirectMessage) error {
	if err := checkPeerAddress(peer.Address, s.cfg.AllowUIDs); err != nil {
		return err
	}
	ticket, err := s.cfg.Client.IssueTicket(ctx, peer.ID)
	if err != nil {
		return fmt.Errorf("issue a ticket: %w", err)
	}
	nc, err := net.DialTimeout("unix", peer.Address, s.cfg.DialTimeout)
	if err != nil {
		return fmt.Errorf("connect to the peer: %w", err)
	}
	defer func() { _ = nc.Close() }()
	c := NewConn(nc)
	raw, err := json.Marshal(dm)
	if err != nil {
		return err
	}
	_ = nc.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout))
	if err := c.Write(Frame{ID: dm.ID, Op: OpDeliver, Ticket: ticket.Ticket, EndpointID: peer.ID, Message: raw}, s.cfg.WriteTimeout); err != nil {
		return err
	}
	_ = nc.SetReadDeadline(time.Now().Add(s.cfg.WriteTimeout))
	answer, err := c.Read(MaxFrame)
	if err != nil {
		return err
	}
	if answer.OK == nil || !*answer.OK {
		if answer.Error != nil {
			return fmt.Errorf("the peer refused the message: %s", answer.Error.Code)
		}
		return errors.New("the peer refused the message")
	}
	return nil
}

// opDeliver receives a direct delivery, verifying the sender's ticket first.
func (s *Server) opDeliver(ctx context.Context, c *localConn, f Frame) error {
	endpoint := s.endpointID()
	if endpoint == "" || f.EndpointID != endpoint {
		return c.conn.ReplyError(f, CodeNotFound, "this bridge is not that endpoint", s.cfg.WriteTimeout)
	}
	verified, err := s.cfg.Client.VerifyTicket(ctx, endpoint, f.Ticket)
	if err != nil {
		return c.conn.ReplyError(f, CodeForbidden, "the ticket is not valid for this endpoint", s.cfg.WriteTimeout)
	}
	var dm DirectMessage
	if err := json.Unmarshal(f.Message, &dm); err != nil || dm.ID == "" {
		return c.conn.ReplyError(f, CodeValidation, "the message is malformed", s.cfg.WriteTimeout)
	}
	if dm.Sender.IdentityID != "" && dm.Sender.IdentityID != verified.Sender.IdentityID {
		return c.conn.ReplyError(f, CodeForbidden, "the message does not come from the ticket's sender", s.cfg.WriteTimeout)
	}
	idem := dm.IdempotencyKey
	if idem == "" {
		idem = dm.ID
	}
	msg := dmsg.Message{
		ID: dm.ID, Kind: dm.Kind, Sender: verified.Sender, Body: dm.Body, IdempotencyKey: &idem,
		CreatedAt: dm.CreatedAt, ExpiresAt: dm.CreatedAt.Add(24 * time.Hour),
	}
	if dm.ReplyTo != "" {
		msg.ReplyTo = &dm.ReplyTo
	}
	if dm.CorrelationID != "" {
		msg.CorrelationID = dm.CorrelationID
	}
	if dm.TaskID != "" {
		msg.TaskID = &dm.TaskID
	}
	added, duplicate, full := s.mailbox.add(msg, "direct")
	switch {
	case full:
		return c.conn.ReplyError(f, CodeQueueFull, "the receiving bridge's queue is full", s.cfg.WriteTimeout)
	case duplicate:
		return c.conn.Reply(f, map[string]any{"accepted": false, "duplicate": true}, s.cfg.WriteTimeout)
	case added:
		return c.conn.Reply(f, map[string]any{"accepted": true}, s.cfg.WriteTimeout)
	default:
		return c.conn.ReplyError(f, CodeInternal, "the message could not be queued", s.cfg.WriteTimeout)
	}
}

// opReceive reads the local mailbox, waiting for a message when asked.
func (s *Server) opReceive(ctx context.Context, c *localConn, f Frame) error {
	if f.WaitSeconds < 0 || f.WaitSeconds > int(appagentmsg.MaxWait.Seconds()) {
		return c.conn.ReplyError(f, CodeValidation, "wait_seconds must be between 0 and 30", s.cfg.WriteTimeout)
	}
	wait := time.Duration(f.WaitSeconds) * time.Second
	entries := s.mailbox.wait(ctx, f.Cursor, f.Limit, wait)
	next := f.Cursor
	if len(entries) > 0 {
		next = entries[len(entries)-1].Seq
	}
	return c.conn.Reply(f, map[string]any{
		"messages": entries, "next_cursor": next,
		"has_more": s.mailbox.size() > len(entries),
	}, s.cfg.WriteTimeout)
}

// opAck removes a handled message and confirms it to the server in turn.
func (s *Server) opAck(c *localConn, f Frame) error {
	if f.DeliveryID != "" {
		c.mu.Lock()
		ch, ok := c.waiting[f.DeliveryID]
		if ok {
			delete(c.waiting, f.DeliveryID)
		}
		c.mu.Unlock()
		if ok {
			close(ch)
		}
		return c.conn.Reply(f, map[string]any{"acked": ok}, s.cfg.WriteTimeout)
	}
	e, ok := s.mailbox.ack(f.MessageID)
	if ok && e.Path == "relay" {
		// A dropped acknowledgement is not a loss: the server delivers the
		// message again after a restart.
		select {
		case s.acks <- e.Msg.ID:
		default:
			s.log.Debug("the ack queue is full; the server will deliver the message again", "message", e.Msg.ID)
		}
	}
	return c.conn.Reply(f, map[string]any{"acked": ok}, s.cfg.WriteTimeout)
}

// opPeers lists live endpoints.
func (s *Server) opPeers(ctx context.Context, c *localConn, f Frame) error {
	filter := dmsg.EndpointFilter{}
	if f.Filter != nil {
		filter = dmsg.EndpointFilter{
			IdentityID: f.Filter.IdentityID, Username: f.Filter.Username,
			HostID: f.Filter.HostID, Capability: f.Filter.Capability,
			Kind: dmsg.EndpointKind(f.Filter.Kind),
		}
	}
	peers, err := s.cfg.Client.Endpoints(ctx, filter, maxPeers)
	if err != nil {
		code, message := errorCode(err)
		return c.conn.ReplyError(f, code, message, s.cfg.WriteTimeout)
	}
	return c.conn.Reply(f, map[string]any{"peers": peers}, s.cfg.WriteTimeout)
}

// opListen registers a subscription secret so KanbanOS can push its events to
// this bridge, and this connection receives them.
func (s *Server) opListen(c *localConn, f Frame) error {
	if f.SubscriptionID == "" || f.Secret == "" {
		return c.conn.ReplyError(f, CodeValidation, "subscription_id and secret are required", s.cfg.WriteTimeout)
	}
	s.mu.Lock()
	s.listeners[f.SubscriptionID] = c
	s.secrets[f.SubscriptionID] = f.Secret
	s.mu.Unlock()
	return c.conn.Reply(f, map[string]any{"listening": true}, s.cfg.WriteTimeout)
}

// enqueueOutbound queues a message for the relay after the server failed.
func (s *Server) enqueueOutbound(in appagentmsg.SendInput) error {
	select {
	case s.outbound <- in:
		return nil
	default:
		return errors.New("queue full")
	}
}

// outboundLoop retries queued sends with backoff; the idempotency key makes a
// retry safe.
func (s *Server) outboundLoop(ctx context.Context) {
	failures := 0
	for {
		var in appagentmsg.SendInput
		select {
		case <-ctx.Done():
			return
		case in = <-s.outbound:
		}
		for {
			reqCtx, cancel := context.WithTimeout(ctx, s.cfg.WriteTimeout)
			_, err := s.cfg.Client.Send(reqCtx, in)
			cancel()
			if err == nil {
				failures = 0
				break
			}
			if ctx.Err() != nil {
				return
			}
			if !Retryable(err) {
				s.log.Warn("a queued message was refused and is dropped", "error", err)
				break
			}
			failures++
			if !sleep(ctx, backoff(failures, 250*time.Millisecond, 30*time.Second)) {
				return
			}
		}
	}
}

// compactBody validates and compacts a message body.
func compactBody(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, errors.New("body is required")
	}
	var out bytes.Buffer
	if !json.Valid(raw) || json.Compact(&out, raw) != nil {
		return nil, errors.New("body must be valid JSON")
	}
	if out.Len() > MaxBodyBytes {
		return nil, fmt.Errorf("body must be at most %d bytes of JSON", MaxBodyBytes)
	}
	return out.Bytes(), nil
}

// errorCode maps a server error to a local error code and a safe message.
func errorCode(err error) (string, string) {
	var api *APIError
	if asAPI(err, &api) {
		switch api.Status {
		case 400:
			return CodeValidation, api.Message
		case 401:
			return CodeUnauthorized, "KanbanOS refused the bridge's credential"
		case 403:
			return CodeForbidden, api.Message
		case 404:
			return CodeNotFound, api.Message
		case 409:
			return CodeConflict, api.Message
		case 429:
			return CodeRateLimited, api.Message
		}
		return CodeUnavailable, "KanbanOS is unavailable"
	}
	return CodeUnavailable, "KanbanOS is unreachable"
}

// backoff doubles per failure up to the cap and spreads over the upper half.
func backoff(failures int, base, max time.Duration) time.Duration {
	d := max
	if shift := failures - 1; shift >= 0 && shift < 20 {
		d = min(max, base<<shift)
	}
	return d/2 + rand.N(d/2+1)
}

// sleep waits for d or until ctx is done; it reports whether the wait ended.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// replayConn replays the already-read first frame before the rest of the
// stream, so udswire can do its own buffering.
type replayConn struct {
	net.Conn
	r io.Reader
}

func (c *replayConn) Read(p []byte) (int, error) { return c.r.Read(p) }
