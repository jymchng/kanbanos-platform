package websocket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	"github.com/kanbanos/platform/internal/shared/authx"
)

const (
	testSecret  = "test-secret"
	testTimeout = 10 * time.Second
)

// memorySource is the event log and inbox in memory.
type memorySource struct {
	mu            sync.Mutex
	events        map[int64]devent.Event
	notifications []dnotification.Notification
	reads         int

	// For tenants that limit reading.
	boards     map[string]string // of each card, by id
	movedFrom  map[int64]string  // the old board, by event
	placeReads int
}

func (s *memorySource) EventHead(context.Context) (int64, []int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	var head int64
	for seq := range s.events {
		head = max(head, seq)
	}
	var missing []int64
	for seq := int64(1); seq < head; seq++ {
		if _, ok := s.events[seq]; !ok {
			missing = append(missing, seq)
		}
	}
	return head, missing, nil
}

func (s *memorySource) after(seq int64, limit int, match func(devent.Event) bool) []devent.Event {
	var out []devent.Event
	for _, evt := range s.events {
		if evt.Seq > seq && match(evt) {
			out = append(out, evt)
		}
	}
	slices.SortFunc(out, func(a, b devent.Event) int { return int(a.Seq - b.Seq) })
	return out[:min(limit, len(out))]
}

func (s *memorySource) EventsAfter(_ context.Context, seq int64, missing []int64, limit int) ([]devent.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	var out []devent.Event
	for _, m := range missing {
		if evt, ok := s.events[m]; ok {
			out = append(out, evt)
		}
	}
	return append(out, s.after(seq, limit, func(devent.Event) bool { return true })...), nil
}

func (s *memorySource) ReplaySince(_ context.Context, tenantID string, sinceSeq int64, limit int) ([]devent.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.after(sinceSeq, limit, func(evt devent.Event) bool { return evt.TenantID == tenantID }), nil
}

func (s *memorySource) NotificationsFor(_ context.Context, recipients []dnotification.Recipient, since time.Time, exclude []string, limit int) ([]dnotification.Notification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []dnotification.Notification
	for _, n := range s.notifications {
		if len(out) < limit && !n.CreatedAt.Before(since) && !slices.Contains(exclude, n.ID) &&
			slices.Contains(recipients, dnotification.Recipient{TenantID: n.TenantID, IdentityID: n.RecipientID}) {
			out = append(out, n)
		}
	}
	return out, nil
}

func (s *memorySource) readCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}

// credentials is an Authenticator whose credentials can be revoked.
type credentials struct {
	mu      sync.Mutex
	revoked map[string]bool
}

func (c *credentials) CheckCredentialActive(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.revoked[id] {
		return errors.New("credential revoked")
	}
	return nil
}

func (c *credentials) revoke(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.revoked[id] = true
}

type fixture struct {
	t          *testing.T
	hub        *Hub
	src        *memorySource
	creds      *credentials
	eventsWake chan struct{}
	inboxWake  chan struct{}
	limits     *limits
	url        string
}

// newFixture runs a hub that polls once an hour, so everything the tests
// receive was caused by a wake-up.
func newFixture(t *testing.T, configure ...func(*Hub)) *fixture {
	t.Helper()
	f := &fixture{
		t: t, src: &memorySource{events: map[int64]devent.Event{}},
		creds:      &credentials{revoked: map[string]bool{}},
		eventsWake: make(chan struct{}, 1), inboxWake: make(chan struct{}, 1),
		limits: &limits{boards: map[string][]string{}},
	}
	f.hub = NewHub(slog.New(slog.NewTextHandler(io.Discard, nil)), testSecret, f.creds, f.src, f.limits)
	f.hub.poll = time.Hour
	for _, fn := range configure {
		fn(f.hub)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.hub.Run(ctx, f.eventsWake, f.inboxWake)
	}()
	srv := httptest.NewServer(http.HandlerFunc(f.hub.HandleWS))
	f.url = "ws" + strings.TrimPrefix(srv.URL, "http")
	t.Cleanup(func() {
		shutdownCtx, stop := context.WithTimeout(context.Background(), testTimeout)
		defer stop()
		if err := f.hub.Shutdown(shutdownCtx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
		cancel()
		<-done
		srv.Close()
	})
	return f
}

func wake(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func taskEvent(seq int64, tenant, taskID string) devent.Event {
	return devent.Event{
		ID: fmt.Sprintf("event-%d", seq), Seq: seq, TenantID: tenant, Type: "task.updated",
		AggregateType: "task", AggregateID: taskID, Payload: json.RawMessage(`{"body":"private text"}`),
	}
}

// store makes events visible without waking the hub.
func (f *fixture) store(events ...devent.Event) {
	f.src.mu.Lock()
	defer f.src.mu.Unlock()
	for _, evt := range events {
		f.src.events[evt.Seq] = evt
	}
}

func (f *fixture) publish(events ...devent.Event) {
	f.store(events...)
	wake(f.eventsWake)
}

func (f *fixture) notify(id, tenant, recipient, body string) {
	f.src.mu.Lock()
	f.src.notifications = append(f.src.notifications, dnotification.Notification{
		ID: id, TenantID: tenant, RecipientID: recipient, Title: "Assigned", Body: body, CreatedAt: time.Now(),
	})
	f.src.mu.Unlock()
	wake(f.inboxWake)
}

func token(t *testing.T, tenant, identity, credential string, ttl time.Duration) string {
	t.Helper()
	tok, err := authx.IssueToken([]byte(testSecret), map[string]any{
		authx.ClaimSub: identity, authx.ClaimTenant: tenant, authx.ClaimCred: credential,
	}, ttl)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

type message struct {
	Type          string                      `json:"type"`
	Seq           int64                       `json:"seq"`
	Removed       bool                        `json:"removed"`
	SinceSeq      int64                       `json:"since_seq"`
	LastSeq       int64                       `json:"last_seq"`
	Window        int                         `json:"window"`
	Event         map[string]any              `json:"event"`
	Payload       *dnotification.Notification `json:"payload"`
	Subscriptions int                         `json:"subscriptions"`
}

type testClient struct {
	t    *testing.T
	conn *websocket.Conn
}

func (f *fixture) dialWith(dialer *websocket.Dialer, tok string) *testClient {
	f.t.Helper()
	conn, _, err := dialer.Dial(f.url+"?token="+tok, nil)
	if err != nil {
		f.t.Fatalf("dial: %v", err)
	}
	f.t.Cleanup(func() { _ = conn.Close() })
	return &testClient{t: f.t, conn: conn}
}

// dial connects and waits until the client is registered.
func (f *fixture) dial(tenant, identity string) *testClient {
	f.t.Helper()
	c := f.dialWith(websocket.DefaultDialer, token(f.t, tenant, identity, "cred-"+identity, time.Hour))
	c.ping()
	return c
}

func (c *testClient) send(v any) {
	c.t.Helper()
	if err := c.conn.WriteJSON(v); err != nil {
		c.t.Fatalf("send: %v", err)
	}
}

func (c *testClient) next(wantType string) message {
	c.t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(testTimeout))
	var m message
	if err := c.conn.ReadJSON(&m); err != nil {
		c.t.Fatalf("waiting for %s: %v", wantType, err)
	}
	if m.Type != wantType {
		c.t.Fatalf("got %+v, want a message of type %s", m, wantType)
	}
	return m
}

func (c *testClient) ping() {
	c.t.Helper()
	c.send(map[string]any{"type": "ping"})
	c.next("pong")
}

func (c *testClient) subscribe(types []string, ids ...string) int {
	c.t.Helper()
	c.send(map[string]any{"type": "subscribe", "types": types, "ids": ids})
	return c.next("subscribed").Subscriptions
}

func (c *testClient) requestReplay(since int64) {
	c.t.Helper()
	c.send(map[string]any{"type": "replay", "replay": map[string]any{"since_seq": since}})
}

// wantSeqs checks that exactly these events arrive next, in this order.
func (c *testClient) wantSeqs(want ...int64) {
	c.t.Helper()
	for _, seq := range want {
		if got := c.next("event").Seq; got != seq {
			c.t.Fatalf("got event %d, want %d", got, seq)
		}
	}
}

func (c *testClient) wantClose(code int) {
	c.t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(testTimeout))
	for {
		_, _, err := c.conn.ReadMessage()
		if err == nil {
			continue
		}
		if !websocket.IsCloseError(err, code) {
			c.t.Fatalf("connection ended with %v, want close code %d", err, code)
		}
		return
	}
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(testTimeout); !done(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestEventsStayInTheirTenantAndCarryNoPayload(t *testing.T) {
	f := newFixture(t)
	a, b := f.dial("t1", "alice"), f.dial("t2", "bob")
	a.subscribe([]string{"all"})
	b.subscribe([]string{"all"})

	f.publish(taskEvent(1, "t1", "x"), taskEvent(2, "t2", "y"), taskEvent(3, "t1", "x"))
	evt := a.next("event")
	if evt.Seq != 1 || evt.Event["type"] != "task.updated" || evt.Event["aggregate_id"] != "x" {
		t.Fatalf("unexpected event %+v", evt)
	}
	if _, ok := evt.Event["payload"]; ok {
		t.Fatalf("live event exposes its payload: %+v", evt.Event)
	}
	a.wantSeqs(3)
	b.wantSeqs(2)

	b.requestReplay(0)
	f.publish(taskEvent(4, "t2", "y"))
	b.wantSeqs(4) // 1 and 3 belong to t1, 2 was already sent

	late := f.dial("t1", "carol")
	late.subscribe([]string{"all"})
	late.requestReplay(0)
	if evt := late.next("event"); evt.Seq != 1 || evt.Event["payload"] != nil {
		t.Fatalf("replayed event: %+v", evt)
	}
	late.wantSeqs(3)
}

func TestSubscriptionMatching(t *testing.T) {
	event := func(typ, aggregate, id string) devent.Event {
		return devent.Event{TenantID: "t1", Type: typ, AggregateType: aggregate, AggregateID: id}
	}
	for _, tc := range []struct {
		name  string
		types []string
		ids   []string
		evt   devent.Event
		want  bool
	}{
		{"no subscription", nil, nil, event("task.updated", "task", "x"), false},
		{"all", []string{"all"}, nil, event("agent.presence", "agent", "x"), true},
		{"all ignores ids", []string{"all"}, []string{"board-1"}, event("task.updated", "task", "x"), true},
		{"task any", []string{"task"}, nil, event("comment.created", "task", "x"), true},
		{"task by id", []string{"task"}, []string{"x"}, event("task.updated", "task", "x"), true},
		{"another task", []string{"task"}, []string{"x"}, event("task.updated", "task", "y"), false},
		{"board sees task changes", []string{"board"}, []string{"b"}, event("task.transitioned", "task", "x"), true},
		{"board ignores comments", []string{"board"}, nil, event("comment.created", "task", "x"), false},
		{"project", []string{"project"}, nil, event("hierarchy.node.moved", "node", "n"), true},
		{"execution", []string{"agent_execution"}, nil, event("agent.execution.started", "agent_execution", "e"), true},
		{"unknown type", []string{"everything"}, nil, event("task.updated", "task", "x"), false},
	} {
		c := newClient(nil, session{tenantID: "t1"}, nil)
		c.subscribe(tc.types, tc.ids)
		if got := c.matches(tc.evt); got != tc.want {
			t.Errorf("%s: matches = %v, want %v", tc.name, got, tc.want)
		}
		other := tc.evt
		other.TenantID = "t2"
		if c.matches(other) {
			t.Errorf("%s: matches an event of another tenant", tc.name)
		}
	}

	c := newClient(nil, session{}, nil)
	ids := make([]string, maxSubscriptions+10)
	for i := range ids {
		ids[i] = fmt.Sprint(i)
	}
	if n := c.subscribe([]string{"task"}, ids); n != maxSubscriptions {
		t.Errorf("%d subscriptions, want the limit %d", n, maxSubscriptions)
	}
}

func TestSubscribeAndUnsubscribeLive(t *testing.T) {
	f := newFixture(t)
	c := f.dial("t1", "alice")
	if n := c.subscribe([]string{"task"}, "x"); n != 1 {
		t.Fatalf("%d subscriptions, want 1", n)
	}
	f.publish(taskEvent(1, "t1", "y"), taskEvent(2, "t1", "x"))
	c.wantSeqs(2)

	watcher := f.dial("t1", "bob")
	watcher.subscribe([]string{"all"})
	c.send(map[string]any{"type": "unsubscribe"})
	c.ping()
	f.publish(taskEvent(3, "t1", "x"))
	watcher.wantSeqs(3)
	f.publish(taskEvent(4, "t1", "x"))
	watcher.wantSeqs(4) // so event 3 has been offered to every client
	f.publish(taskEvent(5, "t1", "x"))
	watcher.wantSeqs(5)
	c.ping()
}

func TestReplayAfterReconnect(t *testing.T) {
	f := newFixture(t)
	first := f.dial("t1", "alice")
	first.subscribe([]string{"task"}, "x")
	f.publish(taskEvent(1, "t1", "x"), taskEvent(2, "t1", "x"))
	first.wantSeqs(1, 2)
	_ = first.conn.Close()

	f.publish(taskEvent(3, "t1", "x"), taskEvent(4, "t1", "y"), taskEvent(5, "t1", "x"))
	second := f.dial("t1", "alice")
	second.subscribe([]string{"task"}, "x")
	// Visible to the replay before the tail has read it.
	f.store(taskEvent(6, "t1", "x"))
	second.requestReplay(2)
	second.wantSeqs(3, 5, 6) // 4 is not subscribed
	f.publish(taskEvent(7, "t1", "x"))
	second.wantSeqs(7) // the tail reads 6 too, but it is not sent again
	second.requestReplay(2)
	second.ping()
}

func TestReplayIsOrderedAndCompleteWhileEventsArrive(t *testing.T) {
	f := newFixture(t)
	const backlog, total = 3 * replayPageSize, 3*replayPageSize + 400
	for seq := int64(1); seq <= backlog; seq++ {
		f.store(taskEvent(seq, "t1", "x"))
	}
	c := f.dial("t1", "alice")
	c.subscribe([]string{"all"})
	c.requestReplay(0)
	c.wantSeqs(1) // the replay is running
	go func() {
		for seq := int64(backlog + 1); seq <= total; seq++ {
			f.publish(taskEvent(seq, "t1", "x"))
		}
	}()
	for seq := int64(2); seq <= total; seq++ {
		c.wantSeqs(seq)
	}
	c.ping()
}

func TestReplayWindowExceededLeavesNoSilentGap(t *testing.T) {
	f := newFixture(t)
	const extra = 10
	for seq := int64(1); seq <= ReplayWindow+extra; seq++ {
		f.store(taskEvent(seq, "t1", "x"))
	}
	c := f.dial("t1", "alice")
	c.subscribe([]string{"task"}, "none") // read, but not sent
	c.requestReplay(0)
	m := c.next("replay_window_exceeded")
	if m.SinceSeq != 0 || m.LastSeq != ReplayWindow || m.Window != ReplayWindow {
		t.Fatalf("notice %+v, want since 0, last and window %d", m, ReplayWindow)
	}

	// The cursor in the notice is the last sequence the server read: resuming
	// from it replays the rest, so nothing is skipped.
	resumed := f.dial("t1", "alice")
	resumed.subscribe([]string{"all"})
	resumed.requestReplay(m.LastSeq)
	for seq := int64(ReplayWindow + 1); seq <= ReplayWindow+extra; seq++ {
		resumed.wantSeqs(seq)
	}
	resumed.ping()
}

func TestReplayWithinTheWindowDoesNotSignal(t *testing.T) {
	f := newFixture(t)
	for seq := int64(1); seq <= ReplayWindow; seq++ {
		f.store(taskEvent(seq, "t1", "x"))
	}
	c := f.dial("t1", "alice")
	c.subscribe([]string{"task"}, "none")
	c.requestReplay(0)
	// A full last page may also be the end of the log: the pong is the next
	// message, so no replay_window_exceeded was sent.
	c.ping()
}

func TestOutOfOrderCommitIsDelivered(t *testing.T) {
	f := newFixture(t)
	f.store(taskEvent(1, "t1", "x"), taskEvent(3, "t1", "x")) // 2 is in flight
	c := f.dial("t1", "alice")
	c.subscribe([]string{"all"})

	f.publish(taskEvent(5, "t1", "x")) // 4 is in flight
	c.wantSeqs(5)
	f.publish(taskEvent(4, "t1", "x"))
	c.wantSeqs(4)
	f.publish(taskEvent(2, "t1", "x"))
	c.wantSeqs(2)
	f.publish(taskEvent(6, "t1", "x"))
	c.wantSeqs(6) // none of the late ones is repeated
}

func TestTailTracksGaps(t *testing.T) {
	start := time.Now()
	tl := &tail{seq: 10}
	tl.advance(13, start)
	if got := tl.missing(); !slices.Equal(got, []int64{11, 12}) {
		t.Fatalf("missing %v, want 11 and 12", got)
	}
	tl.advance(12, start)
	tl.advance(15, start.Add(overlapWindow/2))
	tl.expire(start.Add(overlapWindow))
	if got := tl.missing(); tl.seq != 15 || !slices.Equal(got, []int64{14}) {
		t.Fatalf("at %d missing %v, want 15 and 14", tl.seq, got)
	}
	tl.advance(1_000_000, start)
	if got := tl.missing(); len(got) != maxGaps || got[len(got)-1] != 999_999 {
		t.Fatalf("%d gaps, want the %d newest", len(got), maxGaps)
	}
}

func TestSlowClientIsDroppedWithoutDelayingOthers(t *testing.T) {
	f := newFixture(t)
	slow := f.dialWith(&websocket.Dialer{NetDial: func(network, addr string) (net.Conn, error) {
		conn, err := net.Dial(network, addr)
		if err == nil {
			err = conn.(*net.TCPConn).SetReadBuffer(4096)
		}
		return conn, err
	}}, token(t, "t1", "alice", "slow", time.Hour))
	slow.ping()
	fast := f.dial("t1", "alice")

	connected := func() int { return len(f.hub.tenantClients("t1")) }
	body := strings.Repeat("x", 16<<10)
	// The slow client never reads. Its socket buffers fill up, then its
	// queue, then it is dropped.
	sent := 0
	for ; connected() == 2; sent++ {
		if sent == 20*sendQueueSize {
			t.Fatal("the slow client was never dropped")
		}
		begin := time.Now()
		id := fmt.Sprint(sent)
		f.notify(id, "t1", "alice", body)
		if got := fast.next("notification"); got.Payload.ID != id {
			t.Fatalf("got notification %s, want %s", got.Payload.ID, id)
		}
		if d := time.Since(begin); d > writeWait/2 {
			t.Fatalf("delivery took %v next to a slow client", d)
		}
		f.src.mu.Lock()
		f.src.notifications = nil
		f.src.mu.Unlock()
	}
	if sent < sendQueueSize {
		t.Fatalf("dropped after only %d messages", sent)
	}
	fast.ping()
}

func TestPresenceCountsConnectionsPerTenant(t *testing.T) {
	f := newFixture(t)
	tab1, tab2 := f.dial("t1", "alice"), f.dial("t1", "alice")
	f.dial("t2", "bob")
	present := func(tenant string, want ...string) func() bool {
		return func() bool { return slices.Equal(f.hub.Presence(tenant), want) }
	}
	if !present("t1", "alice")() || !present("t2", "bob")() {
		t.Fatalf("presence t1 %v, t2 %v", f.hub.Presence("t1"), f.hub.Presence("t2"))
	}
	_ = tab1.conn.Close()
	eventually(t, "the first tab to disconnect", func() bool { return len(f.hub.tenantClients("t1")) == 1 })
	if !present("t1", "alice")() {
		t.Fatal("alice disappeared although one tab is still open")
	}
	_ = tab2.conn.Close()
	eventually(t, "alice to leave", func() bool { return len(f.hub.Presence("t1")) == 0 })
	if !present("t2", "bob")() {
		t.Fatal("bob left with alice")
	}
}

func TestNotificationsReachOnlyTheirRecipient(t *testing.T) {
	f := newFixture(t)
	tab1, tab2 := f.dial("t1", "alice"), f.dial("t1", "alice")
	bob, foreign := f.dial("t1", "bob"), f.dial("t2", "alice")

	f.notify("n1", "t1", "alice", "hello")
	for _, c := range []*testClient{tab1, tab2} {
		if n := c.next("notification").Payload; n.ID != "n1" || n.Body != "hello" {
			t.Fatalf("got %+v", n)
		}
	}
	f.notify("n2", "t1", "bob", "")
	f.notify("n3", "t2", "alice", "")
	f.notify("n4", "t1", "alice", "")
	for c, want := range map[*testClient]string{bob: "n2", foreign: "n3", tab1: "n4", tab2: "n4"} {
		if n := c.next("notification").Payload; n.ID != want {
			t.Fatalf("got %s, want %s", n.ID, want)
		}
	}
}

func TestConnectionEndsWithItsCredential(t *testing.T) {
	f := newFixture(t, func(h *Hub) { h.credentialCheck = 10 * time.Millisecond })
	alice, bob := f.dial("t1", "alice"), f.dial("t1", "bob")
	f.creds.revoke("cred-alice")
	alice.wantClose(websocket.ClosePolicyViolation)
	bob.ping()

	_, resp, err := websocket.DefaultDialer.Dial(f.url+"?token="+token(t, "t1", "alice", "cred-alice", time.Hour), nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("reconnect with a revoked credential: %v", err)
	}

	expiring := f.dialWith(websocket.DefaultDialer, token(t, "t1", "carol", "", time.Second))
	expiring.wantClose(websocket.ClosePolicyViolation)
}

func TestOversizedMessageEndsTheConnection(t *testing.T) {
	f := newFixture(t)
	c := f.dial("t1", "alice")
	c.send(map[string]any{"type": "subscribe", "types": []string{strings.Repeat("x", readLimit)}})
	eventually(t, "the connection to end", func() bool { return len(f.hub.tenantClients("t1")) == 0 })
}

func TestIdleHubDoesNotReadTheLog(t *testing.T) {
	f := newFixture(t, func(h *Hub) { h.poll = time.Millisecond })
	time.Sleep(20 * time.Millisecond)
	if n := f.src.readCount(); n != 0 {
		t.Fatalf("%d reads before anyone connected", n)
	}
	c := f.dial("t1", "alice")
	eventually(t, "the poll", func() bool { return f.src.readCount() > 2 })
	_ = c.conn.Close()
	eventually(t, "the tail to stop", func() bool {
		f.hub.mu.Lock()
		defer f.hub.mu.Unlock()
		return f.hub.tail == nil
	})
	before := f.src.readCount()
	f.publish(taskEvent(1, "t1", "x"))
	time.Sleep(20 * time.Millisecond)
	if n := f.src.readCount(); n != before {
		t.Fatalf("%d reads after everyone left", n-before)
	}

	c = f.dial("t1", "alice")
	c.subscribe([]string{"all"})
	f.publish(taskEvent(2, "t1", "x"))
	c.wantSeqs(2) // starts at the end of the log, 1 is only in the replay
}

func TestShutdownClosesConnections(t *testing.T) {
	f := newFixture(t)
	c := f.dial("t1", "alice")
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	if err := f.hub.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	c.wantClose(websocket.CloseGoingAway)
	_, resp, err := websocket.DefaultDialer.Dial(f.url+"?token="+token(t, "t1", "alice", "", time.Hour), nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("connection after shutdown: %v", err)
	}
}
