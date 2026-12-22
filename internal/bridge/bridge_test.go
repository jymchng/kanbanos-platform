package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	"github.com/kanbanos/platform/internal/shared/udswire"
)

// --- helpers ---

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// shortDir is a private temporary directory with a path short enough for a
// socket address.
func shortDir(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "kbridge")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func waitFor(t testing.TB, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// running is one bridge in a test.
type running struct {
	srv    *Server
	socket string
	cancel context.CancelFunc
	done   chan error
	once   sync.Once
	err    error
}

func startBridge(t testing.TB, f *fakeKanbanOS, token, hostID, session string, tweak ...func(*Config)) *running {
	t.Helper()
	cfg := Config{
		Client: NewClient(f.url(), token), Logger: discardLogger(),
		HostID: hostID, Session: session,
		SocketPath: filepath.Join(f.dir, session+".sock"),
		Lease:      10 * time.Minute, QueueLimit: 100, MaxBackoff: 300 * time.Millisecond,
	}
	for _, fn := range tweak {
		fn(&cfg)
	}
	srv := NewServer(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{srv: srv, socket: cfg.SocketPath, cancel: cancel, done: make(chan error, 1)}
	go func() { r.done <- srv.Run(ctx) }()
	t.Cleanup(func() { r.stop(t) })
	waitFor(t, "the bridge socket", func() bool {
		_, err := os.Stat(cfg.SocketPath)
		return err == nil
	})
	waitFor(t, "the endpoint", func() bool { return srv.EndpointID() != "" })
	return r
}

func (r *running) stop(t testing.TB) {
	t.Helper()
	r.once.Do(func() {
		r.cancel()
		select {
		case r.err = <-r.done:
		case <-time.After(40 * time.Second):
			t.Error("the bridge did not stop")
		}
	})
	if r.err != nil {
		t.Errorf("bridge stopped with %v", r.err)
	}
}

func dialBridge(t testing.TB, socket string) *Conn {
	t.Helper()
	nc, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = nc.Close() })
	return NewConn(nc)
}

var requestCounter atomic.Int64

// call sends one request and returns its answer. Anything else is unexpected,
// except the answer to a receive that is still waiting.
func call(t testing.TB, c *Conn, f Frame) Frame {
	t.Helper()
	f.ID = fmt.Sprintf("req-%d", requestCounter.Add(1))
	if err := c.Write(f, 5*time.Second); err != nil {
		t.Fatalf("write %s: %v", f.Op, err)
	}
	return await(t, c, f.ID)
}

// await reads until the answer with the given id arrives.
func await(t testing.TB, c *Conn, id string) Frame {
	t.Helper()
	_ = c.NetConn().SetReadDeadline(time.Now().Add(30 * time.Second))
	for {
		answer, err := c.Read(MaxReplyFrame)
		if err != nil {
			t.Fatalf("read answer %s: %v", id, err)
		}
		if answer.ID == id {
			return answer
		}
		if answer.Op == OpEvent {
			t.Fatalf("an unexpected event: %+v", answer.Delivery)
		}
	}
}

type receivePage struct {
	Messages   []Entry `json:"messages"`
	NextCursor int64   `json:"next_cursor"`
	HasMore    bool    `json:"has_more"`
}

func receive(t testing.TB, c *Conn, cursor int64, limit, waitSeconds int) receivePage {
	t.Helper()
	answer := call(t, c, Frame{Op: OpReceive, Cursor: cursor, Limit: limit, WaitSeconds: waitSeconds})
	if answer.OK == nil || !*answer.OK {
		t.Fatalf("receive failed: %+v", answer.Error)
	}
	var page receivePage
	if err := json.Unmarshal(answer.Result, &page); err != nil {
		t.Fatal(err)
	}
	return page
}

// receiveUntil reads until want messages are queued (they stay until acked).
func receiveUntil(t testing.TB, c *Conn, want int) receivePage {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		page := receive(t, c, 0, 100, 2)
		if len(page.Messages) >= want {
			return page
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d messages arrived", len(page.Messages), want)
		}
	}
}

func resultPath(t testing.TB, answer Frame) string {
	t.Helper()
	if answer.OK == nil || !*answer.OK {
		t.Fatalf("request failed: %+v", answer.Error)
	}
	var out struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(answer.Result, &out); err != nil {
		t.Fatal(err)
	}
	return out.Path
}

// --- tests ---

// pair is alice's and bob's bridge, with a client connection to each.
type pair struct {
	f                *fakeKanbanOS
	a, b             *running
	ca, cb           *Conn
	aliceID, bobID   string
	aliceTok, bobTok string
}

func newPair(t testing.TB, hostA, hostB string, tweak ...func(*Config)) *pair {
	t.Helper()
	p := &pair{f: newFake(t)}
	p.aliceTok, p.bobTok = p.f.addIdentity("alice"), p.f.addIdentity("bob")
	p.aliceID, p.bobID = p.f.identityID(p.aliceTok), p.f.identityID(p.bobTok)
	p.a = startBridge(t, p.f, p.aliceTok, hostA, "a", tweak...)
	p.b = startBridge(t, p.f, p.bobTok, hostB, "b", tweak...)
	p.ca, p.cb = dialBridge(t, p.a.socket), dialBridge(t, p.b.socket)
	return p
}

type sent struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Queued bool   `json:"queued"`
}

func send(t testing.TB, c *Conn, f Frame) sent {
	t.Helper()
	f.Op = OpSend
	if f.Kind == "" {
		f.Kind = "event"
	}
	if f.Body == nil {
		f.Body = json.RawMessage(`{"hello":"world"}`)
	}
	answer := call(t, c, f)
	resultPath(t, answer) // fails the test on an error
	var out sent
	if err := json.Unmarshal(answer.Result, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func sendTo(t testing.TB, c *Conn, identityID string) sent {
	t.Helper()
	return send(t, c, Frame{To: &Target{IdentityID: identityID}})
}

func wantCode(t testing.TB, what string, answer Frame, code string) {
	t.Helper()
	if answer.Error == nil || answer.Error.Code != code {
		t.Fatalf("%s: answer %+v (error %+v), want %s", what, answer, answer.Error, code)
	}
}

// ackAll acknowledges a page and returns how often each message was in it.
func ackAll(t testing.TB, c *Conn, page receivePage) map[string]int {
	t.Helper()
	seen := map[string]int{}
	for _, e := range page.Messages {
		seen[e.Msg.ID]++
		answer := call(t, c, Frame{Op: OpAck, MessageID: e.Msg.ID})
		if string(answer.Result) != `{"acked":true}` {
			t.Fatalf("ack of %s: %+v", e.Msg.ID, answer)
		}
	}
	return seen
}

func (f *fakeKanbanOS) ackedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.acked)
}

func TestDirectDelivery(t *testing.T) {
	p := newPair(t, "host-1", "host-1")
	reply := "11111111-2222-4333-8444-555555555555"
	body := json.RawMessage(`{"html":"<b>&</b>"}`)
	first := send(t, p.ca, Frame{To: &Target{Username: "bob"}, Kind: "reply", ReplyTo: reply, CorrelationID: "c1", Body: body})
	second := send(t, p.ca, Frame{To: &Target{EndpointID: p.b.srv.EndpointID()}})
	third := sendTo(t, p.ca, p.bobID)
	for _, s := range []sent{first, second, third} {
		if s.Path != "direct" {
			t.Fatalf("sent %+v, want direct", s)
		}
	}
	page := receiveUntil(t, p.cb, 3)
	m := page.Messages[0]
	if m.Path != "direct" || m.Msg.ID != first.ID || m.Msg.Sender.IdentityID != p.aliceID || m.Msg.Kind != "reply" ||
		m.Msg.ReplyTo == nil || *m.Msg.ReplyTo != reply || m.Msg.CorrelationID != "c1" || string(m.Msg.Body) != string(body) {
		t.Errorf("received %+v", m)
	}
	if page.Messages[1].Msg.ID != second.ID || page.Messages[2].Msg.ID != third.ID {
		t.Error("the messages are out of order")
	}
	if p.a.srv.held.Load() != 3 {
		t.Errorf("the sender holds %d messages before they are acknowledged, want 3", p.a.srv.held.Load())
	}
	ackAll(t, p.cb, page)
	waitFor(t, "the sender to let go", func() bool { return p.a.srv.held.Load() == 0 })
	if p.a.srv.DirectSends() != 3 || p.a.srv.RelayedSends() != 0 || p.f.sendCount() != 0 {
		t.Errorf("direct %d, relayed %d, seen by the server %d; want 3, 0, 0", p.a.srv.DirectSends(), p.a.srv.RelayedSends(), p.f.sendCount())
	}
}

// The peer accepted messages and goes away before its agent acknowledged them.
func TestFallbackLosesAndRepeatsNothing(t *testing.T) {
	p := newPair(t, "host-1", "host-1")
	want := map[string]bool{}
	for range 5 {
		s := sendTo(t, p.ca, p.bobID)
		if s.Path != "direct" {
			t.Fatalf("sent %+v, want direct", s)
		}
		want[s.ID] = true
	}
	first := receiveUntil(t, p.cb, 5)
	first.Messages = first.Messages[:2]
	for id := range ackAll(t, p.cb, first) {
		delete(want, id) // handled, must not come again
	}
	waitFor(t, "two confirmations", func() bool { return p.a.srv.held.Load() == 3 })
	p.b.stop(t)
	waitFor(t, "the relayed copies", func() bool { return p.f.sendCount() == 3 && p.a.srv.held.Load() == 0 })
	for range 2 {
		s := sendTo(t, p.ca, p.bobID)
		if s.Path != "relay" {
			t.Fatalf("sent %+v to a missing peer, want relay", s)
		}
		want[s.ID] = true
	}

	b := startBridge(t, p.f, p.bobTok, "host-1", "b")
	cb := dialBridge(t, b.socket)
	got := ackAll(t, cb, receiveUntil(t, cb, len(want)))
	if len(got) != len(want) {
		t.Errorf("received %v, want %v", got, want)
	}
	for id := range want {
		if got[id] != 1 {
			t.Errorf("message %s was received %d times", id, got[id])
		}
	}
	waitFor(t, "the server acknowledgements", func() bool { return p.f.ackedCount() == 5 })
	if page := receive(t, cb, 0, 10, 0); len(page.Messages) != 0 {
		t.Errorf("more messages: %+v", page.Messages)
	}
}

// Only the connection breaks: the receiver gets a second copy of each message
// from the server, shows none twice and confirms them there too.
func TestLostConnectionMakesNoDuplicates(t *testing.T) {
	p := newPair(t, "host-1", "host-1")
	for range 2 {
		sendTo(t, p.ca, p.bobID)
	}
	page := receiveUntil(t, p.cb, 2)
	page.Messages = page.Messages[:1]
	p.a.srv.mu.Lock()
	l := p.a.srv.slots[p.b.srv.EndpointID()].link
	p.a.srv.mu.Unlock()
	_ = l.conn.NetConn().Close()
	waitFor(t, "the relayed copies", func() bool { return p.f.sendCount() == 2 })
	ackAll(t, p.cb, page) // before or after its copy arrived
	waitFor(t, "the first server acknowledgement", func() bool { return p.f.ackedCount() == 1 })
	rest := receiveUntil(t, p.cb, 1)
	if len(rest.Messages) != 1 {
		t.Fatalf("received %d messages, want 1", len(rest.Messages))
	}
	ackAll(t, p.cb, rest)
	waitFor(t, "every copy to be acknowledged", func() bool { return p.f.ackedCount() == 2 })
	if s := sendTo(t, p.ca, p.bobID); s.Path != "direct" {
		t.Errorf("sent %+v after the reconnect, want direct", s)
	}
}

func TestDifferentHostsUseTheRelay(t *testing.T) {
	p := newPair(t, "host-a", "host-b")
	request := send(t, p.ca, Frame{To: &Target{Username: "bob"}, Kind: "request", CorrelationID: "c1"})
	got := receiveUntil(t, p.cb, 1).Messages[0]
	if got.Path != "relay" || got.Msg.ID != request.ID || got.Msg.Sender.Username != "alice" {
		t.Fatalf("bob received %+v", got)
	}
	send(t, p.cb, Frame{To: &Target{IdentityID: got.Msg.Sender.IdentityID}, Kind: "reply", ReplyTo: got.Msg.ID, CorrelationID: "c1"})
	reply := receiveUntil(t, p.ca, 1).Messages[0]
	if reply.Path != "relay" || reply.Msg.ReplyTo == nil || *reply.Msg.ReplyTo != request.ID {
		t.Fatalf("alice received %+v", reply)
	}
	if p.a.srv.DirectSends()+p.b.srv.DirectSends() != 0 || p.f.sendCount() != 2 {
		t.Error("the messages did not go through the server only")
	}
}

// What the server has to decide, or every session has to see, is relayed.
func TestRelayedOnPurpose(t *testing.T) {
	p := newPair(t, "host-1", "host-1")
	to := &Target{IdentityID: p.bobID}
	for name, f := range map[string]Frame{
		"task":    {To: to, TaskID: "11111111-2222-4333-8444-555555555555"},
		"own key": {To: to, IdempotencyKey: "build-1"},
	} {
		if s := send(t, p.ca, f); s.Path != "relay" {
			t.Errorf("%s: sent %+v, want relay", name, s)
		}
	}
	// The same key of another sender is another message.
	carol := startBridge(t, p.f, p.f.addIdentity("carol"), "host-1", "c")
	send(t, dialBridge(t, carol.socket), Frame{To: to, IdempotencyKey: "build-1"})
	if n := len(receiveUntil(t, p.cb, 3).Messages); n != 3 {
		t.Errorf("bob received %d messages, want 3", n)
	}

	second := startBridge(t, p.f, p.bobTok, "host-1", "b2")
	p.a.srv.mu.Lock()
	clear(p.a.srv.lookups)
	p.a.srv.mu.Unlock()
	if s := sendTo(t, p.ca, p.bobID); s.Path != "relay" {
		t.Errorf("sent %+v to an identity with two sessions, want relay", s)
	}
	receiveUntil(t, dialBridge(t, second.socket), 1)
	receiveUntil(t, p.cb, 4)
}

func TestServerOutage(t *testing.T) {
	p := newPair(t, "host-a", "host-b", func(c *Config) { c.QueueLimit = 3 })
	p.f.setDown(true)
	var ids []string
	for range 3 {
		s := sendTo(t, p.ca, p.bobID)
		if !s.Queued {
			t.Fatalf("sent %+v, want queued", s)
		}
		ids = append(ids, s.ID)
	}
	wantCode(t, "a full queue", call(t, p.ca, Frame{Op: OpSend, To: &Target{IdentityID: p.bobID}, Kind: "event", Body: json.RawMessage(`1`)}), CodeQueueFull)
	p.f.setDown(false)
	page := receiveUntil(t, p.cb, 3)
	for i, e := range page.Messages {
		if e.Msg.ID != ids[i] {
			t.Errorf("message %d is %s, want %s", i, e.Msg.ID, ids[i])
		}
	}
}

// A full mailbox leaves the rest on the server, and refuses direct messages so
// that they are relayed.
func TestFullMailbox(t *testing.T) {
	p := newPair(t, "host-1", "host-1", func(c *Config) { c.QueueLimit = 4 })
	const n = 10
	for range n {
		answer := call(t, p.ca, Frame{Op: OpSend, To: &Target{IdentityID: p.bobID}, Kind: "event", Body: json.RawMessage(`1`)})
		if answer.Error != nil {
			t.Fatalf("send: %+v", answer.Error)
		}
	}
	if p.f.sendCount() != n-2 {
		t.Errorf("%d messages were relayed, want %d", p.f.sendCount(), n-2)
	}
	seen := map[string]int{}
	waitFor(t, "every message", func() bool {
		for id := range ackAll(t, p.cb, receive(t, p.cb, 0, 10, 0)) {
			seen[id]++
		}
		return len(seen) == n
	})
	for id, times := range seen {
		if times != 1 {
			t.Errorf("%s was received %d times", id, times)
		}
	}
}

func TestLargeMessages(t *testing.T) {
	p := newPair(t, "host-1", "host-1")
	body := json.RawMessage(`"` + strings.Repeat("<", MaxBodyBytes-2) + `"`)
	const n = 12
	for range n {
		if s := send(t, p.ca, Frame{To: &Target{IdentityID: p.bobID}, Body: body}); s.Path != "direct" {
			t.Fatalf("sent %+v, want direct", s)
		}
	}
	var cursor int64
	got := 0
	for {
		page := receive(t, p.cb, cursor, 100, 0)
		for _, e := range page.Messages {
			if len(e.Msg.Body) != len(body) {
				t.Fatalf("a body has %d bytes, want %d", len(e.Msg.Body), len(body))
			}
		}
		got += len(page.Messages)
		cursor = page.NextCursor
		if !page.HasMore {
			break
		}
	}
	if got != n {
		t.Errorf("read %d messages, want %d", got, n)
	}
	wantCode(t, "a body above the limit", call(t, p.ca, Frame{Op: OpSend, To: &Target{IdentityID: p.bobID}, Kind: "event",
		Body: json.RawMessage(`"` + strings.Repeat("x", MaxBodyBytes) + `"`)}), CodeValidation)

	if _, err := p.ca.NetConn().Write([]byte(strings.Repeat("x", MaxFrame+2) + "\n")); err != nil {
		t.Fatal(err)
	}
	refusal, err := p.ca.Read(MaxReplyFrame)
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, "an oversized frame", refusal, CodeInvalidRequest)
}

// An agent acknowledges on the connection on which it waits for more.
func TestReceiveDoesNotBlockAck(t *testing.T) {
	p := newPair(t, "host-1", "host-1")
	s := sendTo(t, p.ca, p.bobID)
	cursor := receiveUntil(t, p.cb, 1).NextCursor
	if err := p.cb.Write(Frame{ID: "wait", Op: OpReceive, Cursor: cursor, WaitSeconds: 30}, time.Second); err != nil {
		t.Fatal(err)
	}
	if answer := call(t, p.cb, Frame{Op: OpAck, MessageID: s.ID}); answer.Error != nil {
		t.Fatalf("ack: %+v", answer.Error)
	}
	next := sendTo(t, p.ca, p.bobID)
	var page receivePage
	if err := json.Unmarshal(await(t, p.cb, "wait").Result, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || page.Messages[0].Msg.ID != next.ID {
		t.Errorf("the waiting receive got %+v", page)
	}
}

func TestTickets(t *testing.T) {
	f := newFake(t)
	aliceToken, bobToken := f.addIdentity("alice"), f.addIdentity("bob")
	b := startBridge(t, f, bobToken, "host-1", "b")
	endpoint := b.srv.EndpointID()
	ticket, err := NewClient(f.url(), aliceToken).IssueTicket(context.Background(), endpoint)
	if err != nil {
		t.Fatal(err)
	}
	open := func(c *Conn, ticket string) Frame {
		return call(t, c, Frame{Op: OpOpen, Ticket: ticket, EndpointID: endpoint})
	}
	const messageID = "11111111-2222-4333-8444-555555555555"
	deliver := func(c *Conn, m DirectMessage) Frame {
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Write(Frame{ID: messageID, Op: OpDeliver, Message: raw}, time.Second); err != nil {
			t.Fatal(err)
		}
		return await(t, c, messageID)
	}
	good := DirectMessage{ID: messageID, Kind: "event", Body: json.RawMessage(`1`)}

	c := dialBridge(t, b.socket)
	wantCode(t, "a message without a ticket", deliver(c, good), CodeUnauthorized)
	wantCode(t, "a forged ticket", open(c, "forged"), CodeForbidden)
	f.expireTickets()
	wantCode(t, "an expired ticket", open(c, ticket.Ticket), CodeForbidden)
	wantCode(t, "a message after refused tickets", deliver(c, good), CodeUnauthorized)
	f.mu.Lock()
	f.expired = false
	f.mu.Unlock()
	if answer := open(c, ticket.Ticket); answer.Error != nil {
		t.Fatalf("a valid ticket was refused: %+v", answer.Error)
	}
	wantCode(t, "a used ticket", open(dialBridge(t, b.socket), ticket.Ticket), CodeForbidden)

	bad := good
	bad.Kind = "reply" // without reply_to
	wantCode(t, "an invalid message", deliver(c, bad), CodeValidation)
	if answer := deliver(c, good); answer.Error != nil {
		t.Fatalf("a valid message was refused: %+v", answer.Error)
	}
	if m := receive(t, dialBridge(t, b.socket), 0, 10, 0).Messages; len(m) != 1 || m[0].Msg.Sender.IdentityID != f.identityID(aliceToken) {
		t.Errorf("received %+v, want one message of the ticket's sender", m)
	}
}

func TestUsers(t *testing.T) {
	s := NewServer(Config{AllowUIDs: []uint32{4242}})
	if !s.uidAllowed(uint32(os.Getuid())) || !s.uidAllowed(4242) || s.uidAllowed(9999) {
		t.Error("wrong users may connect")
	}
	other := &client{s: s} // not of the bridge's own user
	for _, op := range []string{OpSend, OpReceive, OpAck, OpPeers, OpListen} {
		_, err := other.handle(context.Background(), Frame{Op: op})
		if code, _ := errorCode(err); err == nil || code != CodeForbidden {
			t.Errorf("another user's %s: %v, want forbidden", op, err)
		}
	}
}

func TestHostilePeerAddress(t *testing.T) {
	f := newFake(t)
	aliceToken, malloryToken := f.addIdentity("alice"), f.addIdentity("mallory")
	a := startBridge(t, f, aliceToken, "host-1", "a")
	// Mallory publishes a socket of alice's outside the bridge directory.
	other := filepath.Join(shortDir(t), "private.sock")
	ln, err := net.Listen("unix", other)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	touched := make(chan struct{}, 1)
	go func() {
		if _, err := ln.Accept(); err == nil {
			touched <- struct{}{}
		}
	}()
	if _, err := NewClient(f.url(), malloryToken).PublishEndpoint(context.Background(),
		appagentmsg.PublishInput{Kind: "uds", Address: other, HostID: "host-1"}); err != nil {
		t.Fatal(err)
	}
	if s := sendTo(t, dialBridge(t, a.socket), f.identityID(malloryToken)); s.Path != "relay" {
		t.Errorf("sent %+v, want relay", s)
	}
	select {
	case <-touched:
		t.Error("the bridge connected to a socket outside the peer directories")
	default:
	}
}

func TestSocketFile(t *testing.T) {
	base := shortDir(t)
	path := filepath.Join(base, "kanbanos", "a.sock")
	ln, err := Listen(path, false)
	if err != nil {
		t.Fatal(err)
	}
	mode := func(p string) os.FileMode {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()
	}
	if mode(path) != 0o600 || mode(filepath.Dir(path)) != 0o700 {
		t.Errorf("modes are %o and %o, want 600 and 700", mode(path), mode(filepath.Dir(path)))
	}
	if _, err := Listen(path, false); err == nil {
		t.Error("a socket in use was replaced")
	}
	_ = ln.Close() // leaves the file, as a crash does
	next, err := Listen(path, false)
	if err != nil {
		t.Fatalf("a stale socket was not replaced: %v", err)
	}
	ln.Remove()
	if _, err := os.Lstat(path); err != nil {
		t.Error("the old listener removed its successor's socket")
	}
	_ = next.Close()
	next.Remove()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Error("the socket was not removed")
	}

	if err := os.WriteFile(path, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(path, false); err == nil {
		t.Error("a regular file was replaced")
	}
	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(filepath.Join(open, "a.sock"), false); err == nil {
		t.Error("a directory that others can write to was accepted")
	}
	shared, err := Listen(filepath.Join(base, "shared.sock"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer shared.Remove()
	defer func() { _ = shared.Close() }()
	if mode(filepath.Join(base, "shared.sock")) != 0o666 {
		t.Error("a shared socket cannot be reached by the allowed users")
	}
}

func TestCleanShutdown(t *testing.T) {
	f := newFake(t)
	r := startBridge(t, f, f.addIdentity("alice"), "host-1", "a")
	endpoint := r.srv.EndpointID()
	if !f.hasEndpoint(endpoint) {
		t.Fatal("the endpoint was not published")
	}
	r.stop(t)
	if f.hasEndpoint(endpoint) {
		t.Error("the endpoint is still published after shutdown")
	}
	if _, err := os.Stat(r.socket); !os.IsNotExist(err) {
		t.Errorf("the socket file still exists: %v", err)
	}
}

func TestLeaseRenewalAndNewToken(t *testing.T) {
	f := newFake(t)
	token := atomic.Pointer[string]{}
	first := f.addIdentity("alice")
	token.Store(&first)
	client := NewClientFrom(f.url(), func(context.Context) (string, error) { return *token.Load(), nil })
	startBridge(t, f, first, "host-1", "a", func(c *Config) { c.Lease, c.Client = 300*time.Millisecond, client })
	published := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.publishes
	}
	waitFor(t, "renewals", func() bool { return published() >= 3 })

	// The token expires; the source has a new one.
	next := "tok-next"
	f.mu.Lock()
	f.tokens[next] = f.tokens[first]
	delete(f.tokens, first)
	before := f.publishes
	f.mu.Unlock()
	token.Store(&next)
	client.mu.Lock()
	client.asked = time.Time{}
	client.mu.Unlock()
	waitFor(t, "renewals with the new token", func() bool { return published() >= before+2 })
}

func TestEventPush(t *testing.T) {
	f := newFake(t)
	b := startBridge(t, f, f.addIdentity("alice"), "host-1", "b")
	c := dialBridge(t, b.socket)
	push := func(secret string) (*udswire.Conn, net.Conn, error) {
		nc, err := net.Dial("unix", b.socket)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = nc.Close() })
		uc := udswire.NewConn(nc)
		err = udswire.Initiate(uc, udswire.ChannelEvents, "sub-1", secret, 5*time.Second)
		_ = nc.SetDeadline(time.Now().Add(20 * time.Second))
		return uc, nc, err
	}
	if _, _, err := push("secret-1"); err == nil {
		t.Fatal("a push without a listening client was accepted")
	}
	if answer := call(t, c, Frame{Op: OpListen, SubscriptionID: "sub-1", Secret: "secret-1"}); answer.Error != nil {
		t.Fatalf("listen: %+v", answer.Error)
	}
	if _, _, err := push("wrong"); err == nil {
		t.Fatal("a push with a wrong secret was accepted")
	}
	uc, nc, err := push("secret-1")
	if err != nil {
		t.Fatal(err)
	}
	big := json.RawMessage(`"` + strings.Repeat("x", udswire.MaxFrame-200) + `"`)
	event := func(uc *udswire.Conn, id string, body json.RawMessage) {
		t.Helper()
		if err := uc.Write(udswire.Frame{Type: udswire.TypeEvent, ID: id, Event: body}, 5*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	event(uc, "d-1", big)
	event(uc, "d-2", json.RawMessage(`2`)) // does not wait for the first
	for _, want := range []string{"d-1", "d-2"} {
		pushed, err := c.Read(MaxReplyFrame)
		if err != nil {
			t.Fatal(err)
		}
		if pushed.Op != OpEvent || pushed.Delivery == nil || pushed.Delivery.ID != want {
			t.Fatalf("pushed op %s, want event %s", pushed.Op, want)
		}
	}
	acked := func(uc *udswire.Conn, id string) {
		t.Helper()
		if answer := call(t, c, Frame{Op: OpAck, DeliveryID: id}); string(answer.Result) != `{"acked":true}` {
			t.Fatalf("ack: %+v", answer)
		}
		if f, err := uc.Read(udswire.MaxControlFrame); err != nil || f.Type != udswire.TypeAck || f.ID != id {
			t.Fatalf("KanbanOS got %+v, %v, want an ack of %s", f, err, id)
		}
	}
	acked(uc, "d-1")
	// KanbanOS reconnects and repeats what is not acknowledged. The client is
	// still working on it and must not see it twice.
	_ = nc.Close()
	uc, _, err = push("secret-1")
	if err != nil {
		t.Fatal(err)
	}
	event(uc, "d-2", json.RawMessage(`2`))
	if err := uc.Write(udswire.Frame{Type: udswire.TypePing}, time.Second); err != nil {
		t.Fatal(err)
	}
	if f, err := uc.Read(udswire.MaxControlFrame); err != nil || f.Type != udswire.TypePong {
		t.Fatalf("ping: %+v, %v", f, err)
	}
	acked(uc, "d-2") // fails if the event was passed on again
}
