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
	"net/http"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
	"github.com/kanbanos/platform/internal/shared/agentsocket"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/udswire"
)

const (
	// DefaultLease is the endpoint lease; it is renewed at a third of it.
	DefaultLease = 60 * time.Second

	firstFrameTimeout = 5 * time.Second
	shutdownGrace     = 5 * time.Second
	fullPoll          = 200 * time.Millisecond
	maxConnections    = 128
	maxReceives       = 8 // waiting receive requests on one connection
)

// Config is what a bridge needs to run.
type Config struct {
	Client *Client
	Logger *slog.Logger

	// Username names the identity in the default socket path; it is read from
	// KanbanOS when empty.
	Username string
	// HostID groups the endpoints on one machine. Defaults to the host name.
	HostID string
	// Session distinguishes the bridges of one identity on one host.
	Session string
	// SocketPath overrides the default
	// $XDG_RUNTIME_DIR/kanbanos/<username>-<session>.sock.
	SocketPath string
	// PeerDirs are directories, besides the socket's own, in which sockets of
	// peers may be.
	PeerDirs []string
	// AllowUIDs lists further users who may deliver to this bridge: peer
	// bridges and KanbanOS. They cannot send or read as this identity.
	AllowUIDs []uint32
	// Capabilities are published with the endpoint.
	Capabilities []string
	// Lease is the endpoint lease.
	Lease time.Duration
	// QueueLimit bounds the received messages waiting for the agent, and
	// separately the sent messages that are not confirmed yet.
	QueueLimit int

	RequestTimeout time.Duration // one request to KanbanOS, default 10 s
	WriteTimeout   time.Duration // one frame, or a peer's answer to it, default 5 s
	MaxBackoff     time.Duration // default 30 s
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
	if c.Lease <= 0 {
		c.Lease = DefaultLease
	}
	if c.QueueLimit <= 0 {
		c.QueueLimit = DefaultQueueLimit
	}
	if c.RequestTimeout <= 0 {
		c.RequestTimeout = 10 * time.Second
	}
	if c.WriteTimeout <= 0 {
		c.WriteTimeout = 5 * time.Second
	}
	if c.MaxBackoff <= 0 {
		c.MaxBackoff = 30 * time.Second
	}
}

// Server is one bridge.
type Server struct {
	cfg     Config
	log     *slog.Logger
	mailbox *mailbox

	outbox  *queue[*outgoing]
	acks    *queue[string]
	held    atomic.Int64 // messages in the outbox or pending on a link
	sending atomic.Bool  // the outbox loop is working on a message

	links   sync.WaitGroup
	linkCtx context.Context // ends every link

	mu        sync.Mutex
	endpoint  string
	listeners map[string]*listener // by subscription id
	lookups   map[dmsg.EndpointFilter]lookup
	slots     map[string]*slot
	tickets   map[string]time.Time // used ticket ids until they expire

	directSends atomic.Int64
	relaySends  atomic.Int64
	dropped     atomic.Int64
}

// NewServer builds a bridge.
func NewServer(cfg Config) *Server {
	cfg.setDefaults()
	return &Server{
		cfg: cfg, log: cfg.Logger, mailbox: newMailbox(cfg.QueueLimit),
		outbox: newQueue[*outgoing](), acks: newQueue[string](),
		listeners: map[string]*listener{}, lookups: map[dmsg.EndpointFilter]lookup{},
		slots: map[string]*slot{}, tickets: map[string]time.Time{},
	}
}

// EndpointID is the published endpoint, empty before it is published.
func (s *Server) EndpointID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.endpoint
}

// DirectSends and RelayedSends count how messages left this bridge. A direct
// message that had to be repeated through KanbanOS counts in both.
func (s *Server) DirectSends() int64  { return s.directSends.Load() }
func (s *Server) RelayedSends() int64 { return s.relaySends.Load() }

// Run serves until ctx is cancelled, then withdraws the endpoint and removes
// the socket.
func (s *Server) Run(ctx context.Context) error {
	if s.cfg.Client == nil {
		return errors.New("a KanbanOS client is required")
	}
	if runtime.GOOS != "linux" {
		return errors.New("kanbanos-bridge needs Linux: it checks which user connects")
	}
	if err := s.findSocketPath(ctx); err != nil {
		return err
	}
	ln, err := Listen(s.cfg.SocketPath, len(s.cfg.AllowUIDs) > 0)
	if err != nil {
		return err
	}
	defer ln.Remove()
	defer func() { _ = ln.Close() }()
	if err := s.retry(ctx, "publish the endpoint", s.publish); err != nil {
		return err
	}
	s.log.Info("bridge listening", "socket", s.cfg.SocketPath, "endpoint", s.EndpointID(), "host_id", s.cfg.HostID, "session", s.cfg.Session)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.linkCtx = ctx
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	var wg sync.WaitGroup
	for _, loop := range []func(context.Context){s.heartbeat, s.receiveLoop, s.ackLoop, s.outboxLoop} {
		wg.Add(1)
		go func() { defer wg.Done(); loop(ctx) }()
	}
	err = s.accept(ctx, ln, &wg)
	cancel()
	wg.Wait()
	s.links.Wait() // moves unconfirmed messages to the outbox

	grace, cancelGrace := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancelGrace()
	s.flush(grace)
	if err := s.cfg.Client.WithdrawEndpoint(grace, s.EndpointID()); err != nil {
		s.log.Warn("withdrawing the endpoint failed; its lease will end", "error", err)
	}
	return err
}

// accept serves connections until ctx is done.
func (s *Server) accept(ctx context.Context, ln *Listener, wg *sync.WaitGroup) error {
	room := make(chan struct{}, maxConnections)
	for {
		nc, err := ln.AcceptUnix()
		if ctx.Err() != nil {
			if err == nil {
				_ = nc.Close()
			}
			return nil
		}
		if errors.Is(err, net.ErrClosed) {
			return fmt.Errorf("accept: %w", err)
		}
		if err != nil {
			s.log.Warn("accept failed", "error", err)
			sleep(ctx, fullPoll)
			continue
		}
		select {
		case room <- struct{}{}:
		default:
			s.log.Warn("too many connections; refusing one")
			_ = nc.Close()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-room }()
			s.handleConn(ctx, nc)
		}()
	}
}

func (s *Server) findSocketPath(ctx context.Context) error {
	if s.cfg.SocketPath != "" {
		return nil
	}
	if s.cfg.Username == "" {
		if err := s.retry(ctx, "read the identity's name", func(ctx context.Context) (err error) {
			s.cfg.Username, err = s.cfg.Client.Me(ctx)
			return err
		}); err != nil {
			return err
		}
	}
	var err error
	s.cfg.SocketPath, err = DefaultSocketPath(s.cfg.Username, s.cfg.Session)
	return err
}

// retry repeats a startup request while KanbanOS cannot be reached. A refused
// credential ends it: at startup that is a mistake to report.
func (s *Server) retry(ctx context.Context, what string, fn func(context.Context) error) error {
	for failures := 1; ; failures++ {
		reqCtx, cancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
		err := fn(reqCtx)
		cancel()
		if err == nil {
			return nil
		}
		var api *APIError
		if !Retryable(err) || asAPI(err, &api) && api.Status == http.StatusUnauthorized {
			return fmt.Errorf("%s: %w", what, err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.log.Warn("KanbanOS is not available yet", "while", what, "error", err)
		sleep(ctx, backoff(failures, 250*time.Millisecond, s.cfg.MaxBackoff))
	}
}

// publish creates the endpoint or renews its lease.
func (s *Server) publish(ctx context.Context) error {
	ep, err := s.cfg.Client.PublishEndpoint(ctx, appagentmsg.PublishInput{
		Kind: dmsg.EndpointUDS, Address: s.cfg.SocketPath, HostID: s.cfg.HostID,
		SessionLabel: s.cfg.Session, Capabilities: s.cfg.Capabilities, LeaseSeconds: int(s.cfg.Lease.Seconds()),
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endpoint = ep.ID
	return nil
}

func (s *Server) heartbeat(ctx context.Context) {
	failures := 0
	for {
		wait := s.cfg.Lease / 3
		if failures > 0 {
			wait = min(wait, backoff(failures, 250*time.Millisecond, s.cfg.MaxBackoff))
		}
		if !sleep(ctx, wait) {
			return
		}
		reqCtx, cancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
		err := s.publish(reqCtx)
		cancel()
		if err == nil {
			failures = 0
			continue
		}
		if ctx.Err() == nil {
			failures++
			s.log.Warn("renewing the endpoint failed", "error", err, "failures", failures)
		}
	}
}

// requestError is a failure that is reported to the client as is.
type requestError struct{ code, message string }

func (e *requestError) Error() string { return e.code + ": " + e.message }

// client is one accepted connection that speaks the local protocol.
type client struct {
	s    *Server
	conn *Conn
	// own is set for processes of the bridge's user. Others can only deliver.
	own bool
	// peer is who the ticket of an opened connection names.
	peer     *dmsg.Party
	peerFrom time.Time
	receives chan struct{}
}

// handleConn finds out who connected and serves the connection.
func (s *Server) handleConn(ctx context.Context, nc *net.UnixConn) {
	defer func() { _ = nc.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = nc.Close() })
	defer stop()
	uid, err := agentsocket.PeerUID(nc)
	if err != nil || !s.uidAllowed(uid) {
		s.log.Warn("refused a connection from another user", "uid", uid, "error", err)
		return
	}
	_ = nc.SetReadDeadline(time.Now().Add(firstFrameTimeout))
	c := &client{s: s, conn: NewConn(nc), own: uid == uint32(os.Getuid()), receives: make(chan struct{}, maxReceives)}
	line, err := readLine(c.conn.r, MaxFrame)
	if err != nil {
		c.refuseInput(err)
		return
	}
	var first struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &first) == nil && first.Type == udswire.TypeHello {
		s.serveEventPush(&replayConn{Conn: nc, r: io.MultiReader(bytes.NewReader(append(line, '\n')), c.conn.r)})
		return
	}
	f, err := parseFrame(line)
	c.serve(ctx, f, err)
}

// uidAllowed reports whether a user's processes may connect at all.
func (s *Server) uidAllowed(uid uint32) bool {
	return uid == uint32(os.Getuid()) || slices.Contains(s.cfg.AllowUIDs, uid)
}

// refuseInput says why a connection is closed, if it is the client's fault.
func (c *client) refuseInput(err error) {
	for _, known := range []error{ErrFrameTooLarge, ErrMalformed, ErrVersion} {
		if errors.Is(err, known) {
			_ = c.conn.ReplyError(Frame{}, CodeInvalidRequest, known.Error(), c.s.cfg.WriteTimeout)
		}
	}
}

// serve answers requests until the client goes away.
func (c *client) serve(ctx context.Context, f Frame, err error) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
		c.s.forget(c)
	}()
	for ; err == nil; f, err = c.conn.Read(MaxFrame) {
		if f.Op == OpReceive && c.own {
			// Waiting for a message must not hold up acknowledgements.
			select {
			case c.receives <- struct{}{}:
				wg.Add(1)
				go func(f Frame) { // its own copy: the loop reads the next frame into f
					defer wg.Done()
					defer func() { <-c.receives }()
					c.answer(ctx, f)
				}(f)
			default:
				_ = c.conn.ReplyError(f, CodeInvalidRequest, "too many receive requests are waiting", c.s.cfg.WriteTimeout)
			}
		} else if !c.answer(ctx, f) {
			return
		}
		limit := time.Time{} // an agent's connection may be idle
		if c.peer != nil {
			limit = time.Now().Add(3 * pingInterval)
		} else if !c.own {
			limit = time.Now().Add(firstFrameTimeout)
		}
		_ = c.conn.NetConn().SetReadDeadline(limit)
	}
	c.refuseInput(err)
}

// answer handles one request and reports whether the connection is still good.
func (c *client) answer(ctx context.Context, f Frame) bool {
	result, err := c.handle(ctx, f)
	if err == nil {
		return c.conn.Reply(f, result, c.s.cfg.WriteTimeout) == nil
	}
	code, message := errorCode(err)
	return c.conn.ReplyError(f, code, message, c.s.cfg.WriteTimeout) == nil
}

func (c *client) handle(ctx context.Context, f Frame) (any, error) {
	switch f.Op {
	case OpPing:
		if !c.own {
			return nil, nil
		}
		s := c.s
		return map[string]any{
			"endpoint_id": s.EndpointID(), "host_id": s.cfg.HostID, "session": s.cfg.Session,
			"direct_sends": s.DirectSends(), "relayed_sends": s.RelayedSends(),
			"queued": s.mailbox.size(), "unconfirmed": s.held.Load(), "undeliverable": s.dropped.Load(),
		}, nil
	case OpOpen:
		return nil, c.open(ctx, f)
	case OpDeliver:
		return nil, c.accept(f)
	}
	if !c.own {
		return nil, &requestError{CodeForbidden, "only the bridge's own user may do this"}
	}
	switch f.Op {
	case OpSend:
		return c.s.send(ctx, f)
	case OpReceive:
		return c.receive(ctx, f)
	case OpAck:
		if f.DeliveryID != "" {
			return map[string]any{"acked": c.s.ackEvent(c, f.DeliveryID)}, nil
		}
		return map[string]any{"acked": c.s.mailbox.ack(f.MessageID)}, nil
	case OpPeers:
		return c.peers(ctx, f)
	case OpListen:
		return nil, c.s.listen(c, f)
	}
	return nil, &requestError{CodeInvalidRequest, fmt.Sprintf("unknown op %q", f.Op)}
}

// send routes a message: straight to a peer bridge on this host when it can,
// else through KanbanOS, else into the bounded outbox.
func (s *Server) send(ctx context.Context, f Frame) (any, error) {
	if f.To == nil {
		return nil, &requestError{CodeValidation, "to is required"}
	}
	to, peer, err := s.resolve(ctx, *f.To)
	if err != nil {
		return nil, err
	}
	messageID := id.NewID()
	in := appagentmsg.SendInput{
		To: to, Kind: dmsg.MessageKind(f.Kind), ReplyTo: f.ReplyTo, CorrelationID: f.CorrelationID,
		TaskID: f.TaskID, Body: f.Body, TTLSeconds: f.TTLSeconds, IdempotencyKey: f.IdempotencyKey,
	}
	if in.IdempotencyKey == "" {
		in.IdempotencyKey = relayKeyPrefix + messageID
	} else {
		messageID = "" // KanbanOS decides whether it is a repetition
	}
	if in, err = in.Normalize(); err != nil {
		return nil, err
	}
	// KanbanOS has to check keys chosen by the agent and access to tasks.
	if peer != nil && messageID != "" && in.TaskID == "" && s.reserve() {
		if err = s.deliverDirect(ctx, *peer, messageID, newOutgoing(in)); err == nil {
			return map[string]any{"id": messageID, "path": "direct", "recipients": 1}, nil
		}
		s.release()
		if !errors.Is(err, errPeerPaused) {
			s.log.Info("direct delivery failed; using KanbanOS", "endpoint", peer.ID, "error", err)
		}
	}
	if !s.sending.Load() {
		result, err := s.relay(ctx, in)
		if err == nil {
			result["id"] = messageID
			if messageID == "" {
				result["id"] = result["relay_id"]
			}
			return result, nil
		}
		var api *APIError
		if !Retryable(err) || asAPI(err, &api) && api.Status == http.StatusTooManyRequests {
			return nil, err
		}
	}
	if !s.reserve() {
		return nil, &requestError{CodeQueueFull, "KanbanOS cannot be reached and the send queue is full"}
	}
	s.outbox.push(newOutgoing(in))
	result := map[string]any{"path": "relay", "queued": true}
	if messageID != "" {
		result["id"] = messageID
	}
	return result, nil
}

// open authenticates a peer bridge by its ticket.
func (c *client) open(ctx context.Context, f Frame) error {
	refused := &requestError{CodeForbidden, "the ticket is not valid for this endpoint"}
	endpoint := c.s.EndpointID()
	if endpoint == "" || f.EndpointID != endpoint || c.peer != nil {
		return refused
	}
	ctx, cancel := context.WithTimeout(ctx, c.s.cfg.RequestTimeout)
	defer cancel()
	verified, err := c.s.cfg.Client.VerifyTicket(ctx, endpoint, f.Ticket)
	if err != nil {
		if Retryable(err) {
			return err
		}
		return refused
	}
	now := time.Now()
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	for ticketID, expires := range c.s.tickets {
		if now.After(expires) {
			delete(c.s.tickets, ticketID)
		}
	}
	if _, used := c.s.tickets[verified.TicketID]; used {
		return refused
	}
	// Clocks differ; remember it longer than it can be valid.
	c.s.tickets[verified.TicketID] = now.Add(2 * appagentmsg.TicketTTL)
	c.peer, c.peerFrom = &verified.Sender, now
	return nil
}

// accept queues a message from an authenticated peer, by the server's rules.
func (c *client) accept(f Frame) error {
	if c.peer == nil {
		return &requestError{CodeUnauthorized, "open the connection with a ticket first"}
	}
	if time.Since(c.peerFrom) > peerAge {
		return &requestError{CodeExpired, "open a new connection"}
	}
	var m DirectMessage
	if err := json.Unmarshal(f.Message, &m); err != nil || !id.IsValid(m.ID) || m.ID != f.ID {
		return &requestError{CodeValidation, "the message is malformed"}
	}
	in, err := appagentmsg.SendInput{
		To: appagentmsg.Target{IdentityID: c.peer.IdentityID}, Kind: m.Kind, ReplyTo: m.ReplyTo,
		CorrelationID: m.CorrelationID, Body: m.Body, TTLSeconds: m.TTLSeconds,
	}.Normalize()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	msg := dmsg.Message{
		ID: m.ID, Kind: in.Kind, Sender: *c.peer, CorrelationID: in.CorrelationID, Body: in.Body,
		CreatedAt: now, ExpiresAt: now.Add(time.Duration(in.TTLSeconds) * time.Second),
	}
	if in.ReplyTo != "" {
		msg.ReplyTo = &in.ReplyTo
	}
	delivered := func() {
		_ = c.conn.Write(Frame{Op: OpDelivered, MessageID: m.ID}, c.s.cfg.WriteTimeout)
	}
	switch c.s.mailbox.add(msg, "direct", delivered) {
	case full:
		return &requestError{CodeQueueFull, "the receiving bridge's queue is full"}
	case conflict:
		return &requestError{CodeConflict, "the message id is in use"}
	case handled:
		// The peer ignores "delivered" before the answer, and repeats a
		// message only on another path.
		return &requestError{CodeConflict, "the message was already handled"}
	}
	return nil
}

// receive reads the local mailbox, waiting for a message when asked.
func (c *client) receive(ctx context.Context, f Frame) (any, error) {
	if limit := int(appagentmsg.MaxWait.Seconds()); f.WaitSeconds < 0 || f.WaitSeconds > limit {
		return nil, &requestError{CodeValidation, fmt.Sprintf("wait_seconds must be between 0 and %d", limit)}
	}
	entries, more := c.s.mailbox.page(ctx, f.Cursor, f.Limit, time.Duration(f.WaitSeconds)*time.Second)
	next := f.Cursor
	if len(entries) > 0 {
		next = entries[len(entries)-1].Seq
	}
	return map[string]any{"messages": entries, "next_cursor": next, "has_more": more}, nil
}

// peers lists live endpoints.
func (c *client) peers(ctx context.Context, f Frame) (any, error) {
	filter := dmsg.EndpointFilter{}
	if f.Filter != nil {
		filter = dmsg.EndpointFilter{
			IdentityID: f.Filter.IdentityID, Username: f.Filter.Username, HostID: f.Filter.HostID,
			Capability: f.Filter.Capability, Kind: dmsg.EndpointKind(f.Filter.Kind),
		}
	}
	ctx, cancel := context.WithTimeout(ctx, c.s.cfg.RequestTimeout)
	defer cancel()
	peers, err := c.s.cfg.Client.Endpoints(ctx, filter, maxPeers)
	if err != nil {
		return nil, err
	}
	return map[string]any{"peers": peers}, nil
}

// errorCode maps an error to a protocol error code and a message that is safe
// to show.
func errorCode(err error) (string, string) {
	var request *requestError
	if errors.As(err, &request) {
		return request.code, request.message
	}
	var app *apperrors.AppError
	if errors.As(err, &app) {
		return CodeValidation, app.Message
	}
	var api *APIError
	if !asAPI(err, &api) {
		return CodeUnavailable, "KanbanOS cannot be reached"
	}
	switch api.Status {
	case http.StatusBadRequest:
		return CodeValidation, api.Message
	case http.StatusUnauthorized:
		return CodeUnauthorized, "KanbanOS refused the bridge's credentials"
	case http.StatusForbidden:
		return CodeForbidden, api.Message
	case http.StatusNotFound:
		return CodeNotFound, api.Message
	case http.StatusConflict:
		return CodeConflict, api.Message
	case http.StatusTooManyRequests:
		return CodeRateLimited, api.Message
	}
	return CodeUnavailable, "KanbanOS is not available"
}

// backoff doubles per failure up to the cap and spreads over the upper half.
func backoff(failures int, base, limit time.Duration) time.Duration {
	d := limit
	if shift := failures - 1; shift >= 0 && shift < 20 {
		d = min(limit, base<<shift)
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
