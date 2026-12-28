package agentevents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/udswire"
)

const testMaster = "test-master"

// fakePushStore keeps targets, leases and deliveries in memory. The SQL
// version is covered by tests/integration.
type fakePushStore struct {
	mu         sync.Mutex
	targets    map[string]*fakeTarget
	deliveries []PendingPush
	acked      map[string]bool
	wakes      map[int]func(string)
	nextWake   int
}

type fakeTarget struct {
	PushTarget
	stopped   bool
	owner     string
	nextAt    time.Time
	state     string
	lastError string
}

func newFakePushStore() *fakePushStore {
	return &fakePushStore{targets: map[string]*fakeTarget{}, acked: map[string]bool{}, wakes: map[int]func(string){}}
}

func (f *fakePushStore) subscribe(match func(string) bool) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	f.mu.Lock()
	defer f.mu.Unlock()
	key := f.nextWake
	f.nextWake++
	f.wakes[key] = func(subscriptionID string) {
		if match(subscriptionID) {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
	return ch, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.wakes, key)
	}
}

func (f *fakePushStore) notify(subscriptionID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, wake := range f.wakes {
		wake(subscriptionID)
	}
}

func (f *fakePushStore) add(subscriptionID, path string) {
	f.mu.Lock()
	f.targets[subscriptionID] = &fakeTarget{PushTarget: PushTarget{SubscriptionID: subscriptionID, TenantID: "t1",
		IdentityID: "agent-" + subscriptionID, IdentityType: "agent", Path: path, Generation: 1}}
	f.mu.Unlock()
	f.notify(subscriptionID)
}

func (f *fakePushStore) publish(subscriptionID, taskID string) string {
	f.mu.Lock()
	seq := len(f.deliveries) + 1
	deliveryID := fmt.Sprintf("d%d", seq)
	f.deliveries = append(f.deliveries, PendingPush{
		Delivery: devent.Delivery{ID: deliveryID, SubscriptionID: subscriptionID, EventSeq: int64(seq), EventType: "task.updated",
			AggregateType: "task", AggregateID: taskID, Payload: json.RawMessage(`{"secret":"` + taskID + `"}`)},
		TaskID: taskID, Task: &PushTask{},
	})
	f.mu.Unlock()
	f.notify(subscriptionID)
	return deliveryID
}

func (f *fakePushStore) edit(subscriptionID string, fn func(*fakeTarget)) {
	f.mu.Lock()
	fn(f.targets[subscriptionID])
	f.mu.Unlock()
	f.notify(subscriptionID)
}

func (f *fakePushStore) snapshot(subscriptionID string) fakeTarget {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *f.targets[subscriptionID]
}

func (f *fakePushStore) isAcked(deliveryID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.acked[deliveryID]
}

func (f *fakePushStore) ClaimPushTargets(_ context.Context, owner string, _ time.Duration, limit int) ([]PushTarget, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []PushTarget
	for _, t := range f.targets {
		if len(out) < limit && !t.stopped && t.owner == "" && !time.Now().Before(t.nextAt) {
			t.owner = owner
			out = append(out, t.PushTarget)
		}
	}
	return out, nil
}

func (f *fakePushStore) PushAllowed(_ context.Context, t PushTarget, owner string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur := f.targets[t.SubscriptionID]
	return !cur.stopped && cur.owner == owner && cur.Generation == t.Generation, nil
}

func (f *fakePushStore) RenewPushLease(context.Context, PushTarget, string, time.Duration) error {
	return nil
}

func (f *fakePushStore) MarkPushConnected(_ context.Context, t PushTarget, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.targets[t.SubscriptionID].state = devent.DeliveryConnected
	f.targets[t.SubscriptionID].lastError = ""
	return nil
}

func (f *fakePushStore) ReleasePushLease(_ context.Context, t PushTarget, owner string, end PushRelease) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur := f.targets[t.SubscriptionID]
	if cur.owner != owner {
		return errors.New("released a lease that is not held")
	}
	cur.owner = ""
	if cur.Generation == t.Generation {
		cur.state, cur.lastError, cur.Failures = end.State, end.LastError, end.Failures
		cur.nextAt = time.Now().Add(end.RetryAfter)
	}
	return nil
}

func (f *fakePushStore) PendingPushes(_ context.Context, t PushTarget, scope dpolicy.ReadScope, exclude []string, limit int) ([]PendingPush, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []PendingPush
	for _, p := range f.deliveries {
		if len(out) < limit && p.Delivery.SubscriptionID == t.SubscriptionID && scope.Board("", p.TaskID) && !f.acked[p.Delivery.ID] && !slices.Contains(exclude, p.Delivery.ID) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (f *fakePushStore) AckDelivery(_ context.Context, _, _, deliveryID string, _ dpolicy.ReadScope) (*devent.Delivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acked[deliveryID] = true
	return &devent.Delivery{ID: deliveryID}, nil
}

// taskEnforcer allows everything but the hidden tasks, and insists on being
// asked as the subscriber.
type taskEnforcer struct {
	mu     sync.Mutex
	hidden map[string]bool
	boards []string // set in a tenant that limits reading; a card's id is its board
	err    error
}

func (e *taskEnforcer) hide(taskID string, hidden bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.hidden[taskID] = hidden
}

func (e *taskEnforcer) Authorize(ctx context.Context, action, _ string, res dpolicy.Resource) dpolicy.Decision {
	e.mu.Lock()
	defer e.mu.Unlock()
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok || !strings.HasPrefix(idn.ID, "agent-") || idn.Type != appctx.ActorAgent || action != dpolicy.ActionView || res.TenantID != "t1" {
		return dpolicy.Decision{Reason: "not asked as the subscriber"}
	}
	return dpolicy.Decision{Allowed: e.err == nil && !e.hidden[res.ID], Err: e.err}
}

// ReadScope covers the cards that are not hidden; the store applies it.
func (e *taskEnforcer) ReadScope(ctx context.Context, _ string) (dpolicy.ReadScope, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok || !strings.HasPrefix(idn.ID, "agent-") {
		return dpolicy.ReadScope{}, errors.New("not asked as the subscriber")
	}
	return dpolicy.ReadScope{All: len(e.boards) == 0, Boards: slices.Clone(e.boards)}, nil
}

// testListener is an agent. It records received events and acknowledges them
// while ack is true.
type testListener struct {
	ln     net.Listener
	events chan udswire.Frame
	raw    chan struct{} // one per accepted connection
	conns  sync.WaitGroup

	mu   sync.Mutex
	open []net.Conn
}

func startListener(t *testing.T, path, secret string, ack bool) *testListener {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	l := &testListener{ln: ln, events: make(chan udswire.Frame, 1000), raw: make(chan struct{}, 1000)}
	l.conns.Add(1)
	go func() {
		defer l.conns.Done()
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			l.raw <- struct{}{}
			l.mu.Lock()
			l.open = append(l.open, nc)
			l.mu.Unlock()
			l.conns.Add(1)
			go func() {
				defer l.conns.Done()
				defer func() { _ = nc.Close() }()
				conn := udswire.NewConn(nc)
				if _, _, err := udswire.Accept(conn, func(string, string) string { return secret }, time.Second); err != nil {
					return
				}
				for {
					f, err := conn.Read(udswire.MaxFrame)
					if err != nil {
						return
					}
					switch f.Type {
					case udswire.TypeEvent:
						l.events <- f
						if ack {
							_ = conn.Write(udswire.Frame{Type: udswire.TypeAck, ID: f.ID}, time.Second)
						}
					case udswire.TypePing:
						_ = conn.Write(udswire.Frame{Type: udswire.TypePong}, time.Second)
					}
				}
			}()
		}
	}()
	t.Cleanup(l.close)
	return l
}

func (l *testListener) close() {
	_ = l.ln.Close()
	l.mu.Lock()
	for _, c := range l.open {
		_ = c.Close()
	}
	l.mu.Unlock()
	l.conns.Wait()
}

func (l *testListener) next(t *testing.T) string {
	t.Helper()
	select {
	case f := <-l.events:
		return f.ID
	case <-time.After(5 * time.Second):
		t.Fatal("no event arrived")
		return ""
	}
}

func (l *testListener) none(t *testing.T, wait time.Duration) {
	t.Helper()
	select {
	case f := <-l.events:
		t.Fatalf("unexpected event %s", f.ID)
	case <-time.After(wait):
	}
}

func socketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "push")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func startPusher(t *testing.T, store *fakePushStore, enforcer Enforcer, opts PusherOptions) (stop func()) {
	t.Helper()
	if opts.PollInterval == 0 {
		opts.PollInterval = 50 * time.Millisecond
	}
	opts.MinBackoff, opts.MaxBackoff = 10*time.Millisecond, 50*time.Millisecond
	p := NewPusher(store, enforcer, func(ctx context.Context, path string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", path)
	}, testMaster, store.subscribe, slog.New(slog.NewTextHandler(io.Discard, nil)), opts)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); p.Run(ctx) }()
	var once sync.Once
	stop = func() { once.Do(func() { cancel(); <-done }) }
	t.Cleanup(stop)
	return stop
}

func secretOf(subscriptionID string, generation int64) string {
	return udswire.DeriveSecret(testMaster, udswire.ChannelEvents, subscriptionID, generation)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func allowAll() *taskEnforcer { return &taskEnforcer{hidden: map[string]bool{}} }

func TestPushOrderWindowAndReplay(t *testing.T) {
	store, path := newFakePushStore(), filepath.Join(socketDir(t), "a.sock")
	var want []string
	for range 25 {
		want = append(want, store.publish("s1", "task"))
	}
	silent := startListener(t, path, secretOf("s1", 1), false)
	store.add("s1", path)
	stop := startPusher(t, store, allowAll(), PusherOptions{Window: 10})

	for _, id := range want[:10] {
		if got := silent.next(t); got != id {
			t.Fatalf("got %s, want %s", got, id)
		}
	}
	silent.none(t, 150*time.Millisecond) // the window is full
	silent.close()

	// A restarted listener gets everything that was not acknowledged.
	acking := startListener(t, path, secretOf("s1", 1), true)
	for _, id := range want {
		if got := acking.next(t); got != id {
			t.Fatalf("after listener restart: got %s, want %s", got, id)
		}
	}
	eventually(t, "acks", func() bool { return store.isAcked(want[len(want)-1]) })
	acking.none(t, 100*time.Millisecond)

	// A restarted pusher continues where the acknowledgements ended.
	stop()
	if got := store.snapshot("s1"); got.owner != "" || got.state != devent.DeliveryPending {
		t.Errorf("after shutdown: %+v", got)
	}
	next := store.publish("s1", "task")
	startPusher(t, store, allowAll(), PusherOptions{})
	if got := acking.next(t); got != next {
		t.Errorf("after pusher restart: got %s, want %s", got, next)
	}
}

func TestBadListenersDoNotDelayOthers(t *testing.T) {
	store, dir := newFakePushStore(), socketDir(t)
	// Accepts by backlog only, and never answers.
	hung, err := net.Listen("unix", filepath.Join(dir, "hung.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hung.Close() }()
	good := startListener(t, filepath.Join(dir, "good.sock"), secretOf("good", 1), true)
	store.add("hung", filepath.Join(dir, "hung.sock"))
	store.add("dead", filepath.Join(dir, "dead.sock"))
	startPusher(t, store, allowAll(), PusherOptions{HandshakeTimeout: 300 * time.Millisecond})
	store.add("good", filepath.Join(dir, "good.sock"))
	for range 20 {
		store.publish("hung", "task")
		store.publish("dead", "task")
		start := time.Now()
		id := store.publish("good", "task")
		if got := good.next(t); got != id {
			t.Fatalf("got %s, want %s", got, id)
		}
		if took := time.Since(start); took > 250*time.Millisecond {
			t.Errorf("event took %v", took)
		}
	}
	eventually(t, "errors", func() bool {
		return store.snapshot("dead").lastError != "" && store.snapshot("hung").lastError == "the listener stopped responding"
	})
}

func TestSilentListenerIsDropped(t *testing.T) {
	store, path := newFakePushStore(), filepath.Join(socketDir(t), "a.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		nc, err := ln.Accept()
		if err == nil {
			_, _, _ = udswire.Accept(udswire.NewConn(nc), func(string, string) string { return secretOf("s1", 1) }, time.Second)
		} // and then never reads or answers a ping
	}()
	store.add("s1", path)
	startPusher(t, store, allowAll(), PusherOptions{PingInterval: 30 * time.Millisecond, HandshakeTimeout: 200 * time.Millisecond})
	eventually(t, "the timeout", func() bool { return store.snapshot("s1").Failures > 0 })
}

// recordingConn keeps every byte the peer sent.
type recordingConn struct {
	net.Conn
	read strings.Builder
}

func (c *recordingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.read.Write(p[:n])
	return n, err
}

func TestNoEventWithoutHandshake(t *testing.T) {
	store, path := newFakePushStore(), filepath.Join(socketDir(t), "a.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	received := make(chan string, 100)
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			// Answers with a proof for another generation's secret.
			_ = nc.SetDeadline(time.Now().Add(time.Second))
			rec := &recordingConn{Conn: nc}
			_, _, _ = udswire.Accept(udswire.NewConn(rec), func(string, string) string { return secretOf("s1", 2) }, time.Second)
			_, _ = io.Copy(io.Discard, rec)
			_ = nc.Close()
			received <- rec.read.String()
		}
	}()
	store.publish("s1", "task")
	store.add("s1", path)
	startPusher(t, store, allowAll(), PusherOptions{})
	for range 3 {
		got := <-received
		lines := strings.Split(strings.TrimSpace(got), "\n")
		if len(lines) != 2 || !strings.Contains(lines[0], `"type":"hello"`) || !strings.Contains(lines[1], `"type":"error"`) {
			t.Errorf("an unauthenticated listener received %q", got)
		}
	}
	eventually(t, "the reason", func() bool { return strings.HasPrefix(store.snapshot("s1").lastError, "handshake failed") })
}

func TestPushFollowsCurrentPermissions(t *testing.T) {
	store, path, enforcer := newFakePushStore(), filepath.Join(socketDir(t), "a.sock"), allowAll()
	l := startListener(t, path, secretOf("s1", 1), true)
	store.add("s1", path)
	startPusher(t, store, enforcer, PusherOptions{Window: 2, RecheckWithheld: 400 * time.Millisecond})
	want := store.publish("s1", "a")
	if got := l.next(t); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}

	enforcer.hide("a", true)
	var hidden []string
	for range 5 { // more than a window: they must not block later events
		hidden = append(hidden, store.publish("s1", "a"))
	}
	want = store.publish("s1", "b")
	if got := l.next(t); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if store.isAcked(hidden[0]) {
		t.Error("a withheld event was acknowledged")
	}
	enforcer.hide("a", false)
	for _, want := range hidden {
		if got := l.next(t); got != want {
			t.Fatalf("after the permission returned: got %s, want %s", got, want)
		}
	}
}

// The scope is asked for again before every send.
func TestPushFollowsTheReadScope(t *testing.T) {
	store, path := newFakePushStore(), filepath.Join(socketDir(t), "a.sock")
	l := startListener(t, path, secretOf("s1", 1), true)
	store.add("s1", path)
	enforcer := allowAll()
	setBoards := func(boards ...string) {
		enforcer.mu.Lock()
		defer enforcer.mu.Unlock()
		enforcer.boards = boards
	}
	setBoards("a")
	startPusher(t, store, enforcer, PusherOptions{})
	hidden := store.publish("s1", "b")
	if got, want := store.publish("s1", "a"), l.next(t); got != want {
		t.Fatalf("got %s, want %s", want, got)
	}
	setBoards("a", "b")
	if got := l.next(t); got != hidden {
		t.Fatalf("after the role was granted: got %s, want %s", got, hidden)
	}
	setBoards("b")
	store.publish("s1", "a")
	if got, want := store.publish("s1", "b"), l.next(t); got != want {
		t.Fatalf("after the role was withdrawn: got %s, want %s", want, got)
	}
}

func TestPushStopsWithTheSubscription(t *testing.T) {
	store, path := newFakePushStore(), filepath.Join(socketDir(t), "a.sock")
	l := startListener(t, path, secretOf("s1", 1), true)
	store.add("s1", path)
	startPusher(t, store, allowAll(), PusherOptions{})
	first := store.publish("s1", "a")
	l.next(t)
	eventually(t, "the ack", func() bool { return store.isAcked(first) })

	store.edit("s1", func(t *fakeTarget) { t.stopped = true })
	paused := store.publish("s1", "a")
	l.none(t, 200*time.Millisecond)
	eventually(t, "the state", func() bool { return store.snapshot("s1").state == devent.DeliveryStopped })
	store.edit("s1", func(t *fakeTarget) { t.stopped = false })
	if got := l.next(t); got != paused {
		t.Errorf("after resuming: got %s, want %s", got, paused)
	}
	eventually(t, "the ack", func() bool { return store.isAcked(paused) })

	// A new target means a new secret: the old listener gets nothing more.
	store.edit("s1", func(t *fakeTarget) { t.Generation = 2 })
	store.publish("s1", "a")
	l.none(t, 200*time.Millisecond)
}

func TestConnectionCap(t *testing.T) {
	store, dir := newFakePushStore(), socketDir(t)
	var listeners []*testListener
	for i := range 4 {
		sub := fmt.Sprintf("s%d", i)
		path := filepath.Join(dir, sub)
		listeners = append(listeners, startListener(t, path, secretOf(sub, 1), true))
		store.add(sub, path)
	}
	startPusher(t, store, allowAll(), PusherOptions{MaxConnections: 2})
	time.Sleep(200 * time.Millisecond)
	connected := 0
	for _, l := range listeners {
		connected += len(l.raw)
	}
	if connected != 2 {
		t.Errorf("%d connections, want 2", connected)
	}
}

func TestOversizedPayloadIsOmitted(t *testing.T) {
	store, path := newFakePushStore(), filepath.Join(socketDir(t), "a.sock")
	l := startListener(t, path, secretOf("s1", 1), true)
	store.publish("s1", "a")
	store.deliveries[0].Delivery.Payload = json.RawMessage(`"` + strings.Repeat("x", udswire.MaxFrame) + `"`)
	store.add("s1", path)
	startPusher(t, store, allowAll(), PusherOptions{})
	select {
	case f := <-l.events:
		if !f.PayloadOmitted || strings.Contains(string(f.Event), "xxx") {
			t.Errorf("frame = %+v", f)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event arrived")
	}
}

func TestPendingPushResource(t *testing.T) {
	board, workspace := "b1", "w1"
	event := devent.Delivery{AggregateType: "agent", AggregateID: "x"}
	if _, ok := (PendingPush{Delivery: event, TaskID: "gone"}).resource(); ok {
		t.Error("an event of a missing task must be withheld")
	}
	if _, ok := (PendingPush{Delivery: event, BoardID: "gone"}).resource(); ok {
		t.Error("an event of a missing board must be withheld")
	}
	res, ok := (PendingPush{Delivery: event, TaskID: "t1", BoardID: "other", BoardWorkspace: &workspace, Task: &PushTask{BoardID: &board}}).resource()
	if !ok || res.Type != "task" || res.BoardID != &board {
		t.Errorf("task event: %+v", res)
	}
	res, ok = (PendingPush{Delivery: event, BoardID: board, BoardWorkspace: &workspace}).resource()
	if !ok || res.Type != "board" || *res.BoardID != board {
		t.Errorf("board event: %+v", res)
	}
	if res, ok = (PendingPush{Delivery: event}).resource(); !ok || res.Type != "agent" || res.AnyMembership {
		t.Errorf("an event without task or board needs a tenant-level permission: %+v", res)
	}
}

func TestSocketDeliveryRegistration(t *testing.T) {
	ctx := agentCtx("agent-1")
	target := &DeliveryInput{Type: "uds", Path: "/run/a.sock"}
	repo := newFakeRepo()
	svc := newTestService(repo, true)
	if _, err := svc.Create(ctx, "t1", CreateInput{Delivery: target}); !apperrors.Is(err, apperrors.CodeValidation) || !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("feature off: %v", err)
	}

	refusal := error(nil)
	svc.EnableSocketDelivery(SocketDelivery{MasterSecret: testMaster, Check: func(string) error { return refusal }})
	sub, err := svc.Create(ctx, "t1", CreateInput{Delivery: target})
	if err != nil {
		t.Fatal(err)
	}
	if sub.Delivery.Secret != secretOf(sub.ID, sub.Delivery.Generation) {
		t.Error("creating must return the secret")
	}
	first := sub.Delivery.Secret
	read, err := svc.Get(ctx, "t1", sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(read); strings.Contains(string(raw), "secret") || !strings.Contains(string(raw), `"path":"/run/a.sock"`) {
		t.Errorf("read back: %s", raw)
	}

	patch := func(body string) (*devent.Subscription, error) {
		t.Helper()
		var in UpdateInput
		if err := json.Unmarshal([]byte(body), &in); err != nil {
			t.Fatal(err)
		}
		return svc.Update(ctx, "t1", sub.ID, in)
	}
	if got, err := patch(`{"name":"x"}`); err != nil || got.Delivery == nil || got.Delivery.Secret != "" {
		t.Errorf("unrelated patch: %+v, %v", got, err)
	}
	if got, err := patch(`{"delivery":{"type":"uds","path":"/run/a.sock"}}`); err != nil || got.Delivery.Secret == "" || got.Delivery.Secret == first {
		t.Errorf("re-targeting must return a new secret: %+v, %v", got, err)
	}
	refusal = errors.New("refused")
	for _, body := range []string{`{"delivery":{"type":"uds","path":"/x"}}`, `{"delivery":{"type":"tcp","path":"/x"}}`, `{"delivery":{}}`} {
		if _, err := patch(body); !apperrors.Is(err, apperrors.CodeValidation) {
			t.Errorf("%s: %v", body, err)
		}
	}
	if got, err := patch(`{"delivery":null}`); err != nil || got.Delivery != nil {
		t.Errorf("clearing: %+v, %v", got, err)
	}
	refusal, repo.pushTargets = nil, MaxPushTargetsPerIdentity
	if _, err := patch(`{"delivery":{"type":"uds","path":"/x"}}`); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Errorf("limit: %v", err)
	}
}
