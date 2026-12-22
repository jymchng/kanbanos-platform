package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
		SocketPath: filepath.Join(shortDir(t), session+".sock"),
		Lease:      10 * time.Minute, QueueLimit: 100,
		AckTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, DialTimeout: time.Second,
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
		case <-time.After(20 * time.Second):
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

// call sends one request and returns its answer, skipping pushed events.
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
		answer, err := c.Read(MaxFrame)
		if err != nil {
			t.Fatalf("read answer %s: %v", id, err)
		}
		if answer.ID == id {
			return answer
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

func sendMessage(t testing.TB, c *Conn, to Target, idem string) Frame {
	t.Helper()
	return call(t, c, Frame{Op: OpSend, To: &to, Kind: "event", Body: json.RawMessage(`{"hello":"world"}`), IdempotencyKey: idem})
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

// TestDirectThenRelayFallback covers acceptance 1: two bridges on one host use
// the direct path (nothing reaches the server), and when the peer's endpoint is
// gone the same send goes through the relay, with every message arriving once.
func TestDirectThenRelayFallback(t *testing.T) {
	f := newFake(t)
	aliceToken, bobToken := f.addIdentity("alice"), f.addIdentity("bob")
	bobID := f.identityID(bobToken)
	a := startBridge(t, f, aliceToken, "host-1", "a")
	b := startBridge(t, f, bobToken, "host-1", "b")
	ca := dialBridge(t, a.socket)
	cb := dialBridge(t, b.socket)

	var directIDs []string
	for i := range 3 {
		answer := sendMessage(t, ca, Target{IdentityID: bobID}, fmt.Sprintf("direct-%d", i))
		if path := resultPath(t, answer); path != "direct" {
			t.Fatalf("message %d went by %q, want direct", i, path)
		}
		var out struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(answer.Result, &out)
		directIDs = append(directIDs, out.ID)
	}
	if got := a.srv.DirectSends(); got != 3 {
		t.Errorf("direct sends = %d, want 3", got)
	}
	if got := a.srv.RelayedSends(); got != 0 {
		t.Errorf("relayed sends = %d, want 0", got)
	}
	if got := f.sendCount(); got != 0 {
		t.Errorf("the server saw %d messages, want none for direct delivery", got)
	}

	// The peer's socket disappears while its bridge keeps running (clients
	// already connected stay connected): the next send must fall back to the
	// relay.
	if err := os.Remove(b.socket); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		answer := sendMessage(t, ca, Target{IdentityID: bobID}, fmt.Sprintf("relayed-%d", i))
		if path := resultPath(t, answer); path != "relay" {
			t.Fatalf("message %d went by %q, want relay", i, path)
		}
	}
	if got := a.srv.RelayedSends(); got != 3 {
		t.Errorf("relayed sends = %d, want 3", got)
	}
	if got := f.sendCount(); got != 3 {
		t.Errorf("the server saw %d messages, want 3", got)
	}

	page := receiveUntil(t, cb, 6)
	if len(page.Messages) != 6 {
		t.Fatalf("received %d messages, want 6", len(page.Messages))
	}
	seen := map[string]bool{}
	for _, entry := range page.Messages {
		if seen[entry.Msg.ID] {
			t.Fatalf("message %s was delivered twice", entry.Msg.ID)
		}
		seen[entry.Msg.ID] = true
		answer := call(t, cb, Frame{Op: OpAck, MessageID: entry.Msg.ID})
		if answer.OK == nil || !*answer.OK {
			t.Fatalf("ack failed: %+v", answer.Error)
		}
	}
	for _, id := range directIDs {
		if !seen[id] {
			t.Errorf("direct message %s was lost", id)
		}
	}
	waitFor(t, "the server acknowledgements", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.acked) == 3
	})
}

// TestIdempotentDirectDelivery covers duplicate removal on the receiving side:
// one idempotency key is one message, whichever path it takes.
func TestIdempotentDirectDelivery(t *testing.T) {
	f := newFake(t)
	aliceToken, bobToken := f.addIdentity("alice"), f.addIdentity("bob")
	bobID := f.identityID(bobToken)
	a := startBridge(t, f, aliceToken, "host-1", "a")
	b := startBridge(t, f, bobToken, "host-1", "b")
	ca := dialBridge(t, a.socket)
	cb := dialBridge(t, b.socket)

	first := sendMessage(t, ca, Target{IdentityID: bobID}, "same-key")
	if path := resultPath(t, first); path != "direct" {
		t.Fatalf("first send went by %q", path)
	}
	second := sendMessage(t, ca, Target{IdentityID: bobID}, "same-key")
	if path := resultPath(t, second); path != "direct" {
		t.Fatalf("second send went by %q", path)
	}
	page := receive(t, cb, 0, 10, 0)
	if len(page.Messages) != 1 {
		t.Fatalf("received %d messages for one idempotency key, want 1", len(page.Messages))
	}
}

// TestDifferentHostsRelay covers acceptance 2: bridges on different hosts talk
// only through the server.
func TestDifferentHostsRelay(t *testing.T) {
	f := newFake(t)
	aliceToken, bobToken := f.addIdentity("alice"), f.addIdentity("bob")
	bobID := f.identityID(bobToken)
	a := startBridge(t, f, aliceToken, "host-a", "a")
	b := startBridge(t, f, bobToken, "host-b", "b")
	ca := dialBridge(t, a.socket)
	cb := dialBridge(t, b.socket)

	answer := sendMessage(t, ca, Target{IdentityID: bobID}, "")
	if path := resultPath(t, answer); path != "relay" {
		t.Fatalf("send went by %q, want relay", path)
	}
	if got := a.srv.DirectSends(); got != 0 {
		t.Errorf("direct sends = %d, want 0", got)
	}
	if got := f.sendCount(); got != 1 {
		t.Errorf("the server saw %d messages, want 1", got)
	}
	page := receiveUntil(t, cb, 1)
	if len(page.Messages) != 1 || page.Messages[0].Path != "relay" {
		t.Fatalf("received %+v, want one relayed message", page.Messages)
	}
	if page.Messages[0].Msg.Sender.Username != "alice" {
		t.Errorf("sender = %q, want alice", page.Messages[0].Msg.Sender.Username)
	}
	// The recipient answers the same way: a reply also goes through the relay
	// and only the server sees it.
	requestID := page.Messages[0].Msg.ID
	answer = call(t, cb, Frame{Op: OpSend, To: &Target{IdentityID: f.identityID(aliceToken)}, Kind: "reply",
		ReplyTo: requestID, Body: json.RawMessage(`{"answer":"yes"}`)})
	if path := resultPath(t, answer); path != "relay" {
		t.Fatalf("the reply went by %q, want relay", path)
	}
	if got := f.sendCount(); got != 2 {
		t.Errorf("the server saw %d messages, want 2", got)
	}
	reply := receiveUntil(t, ca, 1)
	if len(reply.Messages) != 1 || reply.Messages[0].Msg.ReplyTo == nil || *reply.Messages[0].Msg.ReplyTo != requestID {
		t.Fatalf("the reply did not arrive: %+v", reply.Messages)
	}
}

// TestReconnectAfterServerOutage covers the bounded local queue: a send while
// the server is down is queued, not lost, and reaches the peer afterwards.
func TestReconnectAfterServerOutage(t *testing.T) {
	f := newFake(t)
	aliceToken, bobToken := f.addIdentity("alice"), f.addIdentity("bob")
	bobID := f.identityID(bobToken)
	a := startBridge(t, f, aliceToken, "host-a", "a")
	b := startBridge(t, f, bobToken, "host-b", "b")
	// No direct path between the hosts, so the relay is the only route.
	ca := dialBridge(t, a.socket)
	cb := dialBridge(t, b.socket)

	f.setDown(true)
	answer := sendMessage(t, ca, Target{IdentityID: bobID}, "queued-1")
	if path := resultPath(t, answer); path != "relay" {
		t.Fatalf("send went by %q", path)
	}
	var out struct {
		Queued bool `json:"queued"`
	}
	if err := json.Unmarshal(answer.Result, &out); err != nil || !out.Queued {
		t.Fatalf("send was not reported as queued: %s (%v)", answer.Result, err)
	}
	f.setDown(false)
	page := receiveUntil(t, cb, 1)
	if len(page.Messages) != 1 {
		t.Fatalf("received %d messages after the outage, want 1", len(page.Messages))
	}
	if page.Messages[0].Msg.IdempotencyKey == nil || *page.Messages[0].Msg.IdempotencyKey != "queued-1" {
		t.Errorf("idempotency key = %v", page.Messages[0].Msg.IdempotencyKey)
	}
}

// TestCleanShutdownWithdrawsEndpoint covers acceptance 3's shutdown part.
func TestCleanShutdownWithdrawsEndpoint(t *testing.T) {
	f := newFake(t)
	token := f.addIdentity("alice")
	r := startBridge(t, f, token, "host-1", "a")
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

// TestRefusedUIDPolicy checks the trust decision itself; the kernel-side uid
// is covered by the socket credential test.
func TestRefusedUIDPolicy(t *testing.T) {
	s := NewServer(Config{AllowUIDs: []uint32{4242}})
	if !s.uidAllowed(uint32(os.Getuid())) {
		t.Error("the bridge refused its own user")
	}
	if !s.uidAllowed(4242) {
		t.Error("the bridge refused an allowed uid")
	}
	if s.uidAllowed(9999) {
		t.Error("the bridge accepted a foreign uid")
	}
}

// TestTickets covers forged, expired and valid direct deliveries.
func TestTickets(t *testing.T) {
	f := newFake(t)
	aliceToken, bobToken := f.addIdentity("alice"), f.addIdentity("bob")
	b := startBridge(t, f, bobToken, "host-1", "b")
	cb := dialBridge(t, b.socket)
	endpoint := b.srv.EndpointID()

	envelope := func() json.RawMessage {
		raw, err := json.Marshal(DirectMessage{
			ID: "11111111-2222-4333-8444-555555555555", Kind: "event", Body: json.RawMessage(`{"x":1}`),
			Sender: f.party(f.identityID(aliceToken)), CreatedAt: time.Now(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	deliver := func(ticket string) Frame {
		return call(t, cb, Frame{Op: OpDeliver, Ticket: ticket, EndpointID: endpoint, Message: envelope()})
	}

	if answer := deliver("forged"); answer.OK == nil || *answer.OK || answer.Error == nil || answer.Error.Code != CodeForbidden {
		t.Fatalf("a forged ticket was answered with %+v", answer)
	}

	alice := NewClient(f.url(), aliceToken)
	ticket, err := alice.IssueTicket(context.Background(), endpoint)
	if err != nil {
		t.Fatal(err)
	}
	f.expireTickets()
	if answer := deliver(ticket.Ticket); answer.OK == nil || *answer.OK || answer.Error == nil || answer.Error.Code != CodeForbidden {
		t.Fatalf("an expired ticket was answered with %+v", answer)
	}

	f.mu.Lock()
	f.expired = false
	f.mu.Unlock()
	if answer := deliver(ticket.Ticket); answer.OK == nil || !*answer.OK {
		t.Fatalf("a valid ticket was refused: %+v", answer.Error)
	}
}

// TestEventPushForwarded checks that the bridge accepts KOS-IMP-38's event
// push on its own socket and hands the delivery to a listening client.
func TestEventPushForwarded(t *testing.T) {
	f := newFake(t)
	token := f.addIdentity("alice")
	b := startBridge(t, f, token, "host-1", "b")
	client := dialBridge(t, b.socket)

	if answer := call(t, client, Frame{Op: OpListen, SubscriptionID: "sub-1", Secret: "secret-1"}); answer.OK == nil || !*answer.OK {
		t.Fatalf("listen failed: %+v", answer.Error)
	}

	nc, err := net.Dial("unix", b.socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = nc.Close() }()
	_ = nc.SetDeadline(time.Now().Add(10 * time.Second))
	uc := udswire.NewConn(nc)
	if err := udswire.Initiate(uc, udswire.ChannelEvents, "sub-1", "secret-1", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := uc.Write(udswire.Frame{Type: udswire.TypeEvent, ID: "d-1", Event: json.RawMessage(`{"task":"created"}`)}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	pushed, err := client.Read(MaxFrame)
	if err != nil {
		t.Fatal(err)
	}
	if pushed.Op != OpEvent || pushed.Delivery == nil || pushed.Delivery.ID != "d-1" || string(pushed.Delivery.Event) != `{"task":"created"}` {
		t.Fatalf("pushed %+v", pushed)
	}
	if answer := call(t, client, Frame{Op: OpAck, DeliveryID: "d-1"}); answer.OK == nil || !*answer.OK {
		t.Fatalf("ack failed: %+v", answer.Error)
	}
	ack, err := uc.Read(udswire.MaxControlFrame)
	if err != nil {
		t.Fatal(err)
	}
	if ack.Type != udswire.TypeAck || ack.ID != "d-1" {
		t.Fatalf("KanbanOS got %+v, want an ack for d-1", ack)
	}
}

// TestOversizedLocalFrame covers acceptance 3's oversized frame: the bridge
// closes the connection instead of buffering an unbounded line.
func TestOversizedLocalFrame(t *testing.T) {
	f := newFake(t)
	token := f.addIdentity("alice")
	b := startBridge(t, f, token, "host-1", "a")
	nc, err := net.Dial("unix", b.socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = nc.Close() }()
	if _, err := nc.Write(append(bytes.Repeat([]byte("x"), MaxFrame+10), '\n')); err != nil {
		t.Fatal(err)
	}
	_ = nc.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := nc.Read(make([]byte, 128)); err == nil {
		t.Fatal("the bridge kept the connection open after an oversized frame")
	}
}
