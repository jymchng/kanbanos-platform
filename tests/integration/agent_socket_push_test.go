package integration

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/agentsocket"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/udswire"
)

// pushFixture drives the real worker binary: events are published through the
// outbox and received on real Unix sockets.
type pushFixture struct {
	t         *testing.T
	ctx       context.Context
	store     *postgres.Store
	repo      *postgres.AgentEventRepo
	svc       *appagentevents.Service
	publisher *postgres.OutboxPublisher
	bin       string
	dir       string // allowed for sockets
	agent     string
	boards    [2]string
	tasks     [2]string // one per board
}

func newPushFixture(t *testing.T) *pushFixture {
	ctx, store := requireDatabase(t)
	dir, err := os.MkdirTemp("", "uds")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	f := &pushFixture{t: t, ctx: ctx, store: store, repo: postgres.NewAgentEventRepo(store),
		publisher: postgres.NewOutboxPublisher(store), dir: filepath.Join(dir, "agents"), bin: filepath.Join(dir, "worker"),
		agent: id.NewID(), boards: [2]string{id.NewID(), id.NewID()}, tasks: [2]string{id.NewID(), id.NewID()}}
	if err := os.Mkdir(f.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(ctx, "go", "build", "-o", f.bin, "./cmd/worker")
	build.Dir = filepath.Join("..", "..")
	build.Env = withGoPath(os.Environ())
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/worker: %v\n%s", err, out)
	}

	policy, err := agentsocket.New([]string{f.dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.svc = appagentevents.NewService(f.repo, apppolicy.NewService(postgres.NewPolicyRepo(store)))
	f.svc.EnableSocketDelivery(appagentevents.SocketDelivery{Check: policy.Check, MasterSecret: authSecret})

	mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, username, display_name) VALUES ($1::uuid,$2,'agent',$3,'Push test')`,
		f.agent, seedTenantID, "push-"+f.agent)
	for i, board := range f.boards {
		mustExec(ctx, t, store, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
			VALUES ($1::uuid,$2,$3,$4,'Push test','software_dev','test')`, board, seedTenantID, seedWorkspaceID, "push-"+board)
		mustExec(ctx, t, store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id)
			SELECT $1,$2,$3, COALESCE(max(number),0)+1,'task','Push test','software_dev',1,'backlog','test',$4 FROM tasks WHERE workspace_id=$3`,
			f.tasks[i], seedTenantID, seedWorkspaceID, board)
		mustExec(ctx, t, store, `INSERT INTO memberships (id, tenant_id, identity_id, resource_type, resource_id, role_keys)
			VALUES ($1,$2,$3,'board',$4,'["agent_worker"]')`, id.NewID(), seedTenantID, f.agent, board)
	}
	t.Cleanup(func() {
		clean := context.Background()
		for _, stmt := range []struct {
			sql  string
			args any
		}{
			{`DELETE FROM identities WHERE id=ANY($1::uuid[])`, []string{f.agent}},
			{`DELETE FROM domain_events WHERE aggregate_id=ANY($1::text[])`, f.tasks[:]},
			{`DELETE FROM tasks WHERE id=ANY($1::uuid[])`, f.tasks[:]},
			{`DELETE FROM board_definitions WHERE id=ANY($1::uuid[])`, f.boards[:]},
		} {
			if _, err := store.Exec(clean, stmt.sql, stmt.args); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})
	return f
}

func (f *pushFixture) as() context.Context {
	return appctx.WithIdentity(f.ctx, appctx.IdentityContext{ID: f.agent, TenantID: seedTenantID, Type: appctx.ActorAgent})
}

// startWorker runs the worker and returns once it listens for notifications.
func (f *pushFixture) startWorker() (stop func(sig syscall.Signal)) {
	f.t.Helper()
	name := "push-worker-" + id.NewID()
	var log strings.Builder
	cmd := exec.CommandContext(f.ctx, f.bin)
	cmd.Env = append(os.Environ(), "DATABASE_URL="+databaseURL(f.t), "METRICS_ADDR=127.0.0.1:0",
		"PGAPPNAME="+name, "AUTH_SECRET="+authSecret, agentsocket.EnvDirs+"="+f.dir)
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		f.t.Fatalf("start worker: %v", err)
	}
	var once sync.Once
	stop = func(sig syscall.Signal) {
		once.Do(func() {
			_ = cmd.Process.Signal(sig)
			_ = cmd.Wait()
			if f.t.Failed() {
				f.t.Logf("worker log:\n%s", log.String())
			}
			if strings.Contains(log.String(), "kus_") {
				f.t.Error("the worker logged a handshake secret")
			}
		})
	}
	f.t.Cleanup(func() { stop(syscall.SIGTERM) })
	waitFor(f.t, 20*time.Second, "worker to listen", func() bool {
		return scalar[bool](f.ctx, f.t, f.store, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE application_name=$1 AND query='LISTEN "`+postgres.AgentPushChannel+`"')`, name)
	})
	return stop
}

// allAcked waits until every stored delivery is acknowledged; an event whose
// acknowledgement was still under way is rightly sent again.
func (f *pushFixture) allAcked(subID string) {
	f.t.Helper()
	waitFor(f.t, 5*time.Second, "acks", func() bool {
		return scalar[int64](f.ctx, f.t, f.store, `SELECT count(*) FROM agent_event_deliveries WHERE subscription_id=$1 AND acked_at IS NULL`, subID) == 0
	})
}

func (f *pushFixture) subscribe(path string) *devent.Subscription {
	f.t.Helper()
	sub, err := f.svc.Create(f.as(), seedTenantID, appagentevents.CreateInput{
		EventTypes: []string{"test.push"}, Delivery: &appagentevents.DeliveryInput{Type: "uds", Path: path}})
	if err != nil {
		f.t.Fatalf("subscribe: %v", err)
	}
	if sub.Delivery == nil || sub.Delivery.Secret == "" {
		f.t.Fatalf("no secret returned: %+v", sub)
	}
	return sub
}

// publish commits one event about a task and returns its id.
func (f *pushFixture) publish(task string) string {
	f.t.Helper()
	evt := devent.New(seedTenantID, "test.push", "task", task, "system", "system", json.RawMessage(`{"marker":"push-payload"}`))
	if err := f.publisher.Publish(f.ctx, evt); err != nil {
		f.t.Fatalf("publish: %v", err)
	}
	return evt.ID
}

func (f *pushFixture) delivery(subID string) *devent.DeliveryTarget {
	f.t.Helper()
	sub, err := f.repo.GetSubscription(f.ctx, seedTenantID, subID)
	if err != nil {
		f.t.Fatal(err)
	}
	return sub.Delivery
}

// fannedOut waits until the worker has stored the delivery of an event.
func (f *pushFixture) fannedOut(subID, eventID string) {
	f.t.Helper()
	waitFor(f.t, 5*time.Second, "fan-out", func() bool {
		return scalar[bool](f.ctx, f.t, f.store, `SELECT EXISTS (SELECT 1 FROM agent_event_deliveries WHERE subscription_id=$1 AND event_id=$2)`, subID, eventID)
	})
}

type pushed struct {
	devent.Delivery
	at time.Time
}

// pushListener is an agent process listening on one socket.
type pushListener struct {
	t      *testing.T
	ln     net.Listener
	events chan pushed

	mu     sync.Mutex
	secret string
	ack    bool
	conns  []net.Conn
}

func listenForPush(t *testing.T, path string, ack bool) *pushListener {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	l := &pushListener{t: t, ln: ln, events: make(chan pushed, 1000), ack: ack}
	t.Cleanup(l.close)
	return l
}

// serve accepts connections; an agent has its secret only after registering.
func (l *pushListener) serve(secret string) {
	l.secret = secret
	go func() {
		for {
			nc, err := l.ln.Accept()
			if err != nil {
				return
			}
			l.mu.Lock()
			l.conns = append(l.conns, nc)
			l.mu.Unlock()
			go l.handle(nc)
		}
	}()
}

func (l *pushListener) handle(nc net.Conn) {
	defer func() { _ = nc.Close() }()
	conn := udswire.NewConn(nc)
	if _, _, err := udswire.Accept(conn, func(string, string) string { return l.secret }, 5*time.Second); err != nil {
		return
	}
	for {
		frame, err := conn.Read(udswire.MaxFrame)
		if err != nil {
			return
		}
		switch frame.Type {
		case udswire.TypeEvent:
			p := pushed{at: time.Now()}
			if err := json.Unmarshal(frame.Event, &p.Delivery); err != nil {
				l.t.Errorf("event: %v", err)
				return
			}
			l.events <- p
			if l.ack {
				_ = conn.Write(udswire.Frame{Type: udswire.TypeAck, ID: frame.ID}, time.Second)
			}
		case udswire.TypePing:
			_ = conn.Write(udswire.Frame{Type: udswire.TypePong}, time.Second)
		}
	}
}

func (l *pushListener) close() {
	_ = l.ln.Close()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.conns {
		_ = c.Close()
	}
}

func (l *pushListener) want(eventIDs ...string) (last pushed) {
	l.t.Helper()
	for i, eventID := range eventIDs {
		select {
		case last = <-l.events:
			if last.EventID != eventID {
				l.t.Fatalf("event %d of %d is %s, want %s", i+1, len(eventIDs), last.EventID, eventID)
			}
		case <-time.After(20 * time.Second):
			l.t.Fatalf("event %d of %d did not arrive", i+1, len(eventIDs))
		}
	}
	return last
}

func (l *pushListener) wantNone(wait time.Duration) {
	l.t.Helper()
	select {
	case p := <-l.events:
		l.t.Fatalf("unexpected event %s (seq %d)", p.EventID, p.EventSeq)
	case <-time.After(wait):
	}
}

func TestAgentSocketPush(t *testing.T) {
	f := newPushFixture(t)
	path := func(name string) string { return filepath.Join(f.dir, name+".sock") }
	stopWorker := f.startWorker()

	t.Run("latency with a hung and a dead listener", func(t *testing.T) {
		good, hung, dead := listenForPush(t, path("good"), true), listenForPush(t, path("hung"), false), listenForPush(t, path("dead"), false)
		subs := map[string]*devent.Subscription{"hung": f.subscribe(path("hung")), "dead": f.subscribe(path("dead"))}
		_ = hung // never accepts
		dead.close()
		sub := f.subscribe(path("good"))
		good.serve(sub.Delivery.Secret)
		waitFor(t, 15*time.Second, "connection", func() bool { return f.delivery(sub.ID).State == devent.DeliveryConnected })
		var last pushed
		var tooks []time.Duration
		for range 20 {
			eventID := f.publish(f.tasks[0])
			committed := time.Now()
			last = good.want(eventID)
			took := last.at.Sub(committed)
			tooks = append(tooks, took)
			t.Logf("received %v after publish", took)
			if !scalar[bool](f.ctx, t, f.store, `SELECT published_at IS NOT NULL FROM domain_events WHERE id=$1`, eventID) {
				t.Error("the outbox lags behind")
			}
		}
		// A shared CI runner can hiccup on a single event; the intent is
		// typical latency, so tolerate a couple of outliers.
		slow := 0
		for _, took := range tooks {
			if took > 250*time.Millisecond {
				slow++
			}
		}
		if slow > 2 {
			t.Errorf("%d of %d events took over 250ms (want at most 2): %v", slow, len(tooks), tooks)
		}
		waitFor(t, 15*time.Second, "cursor", func() bool {
			got, err := f.repo.GetSubscription(f.ctx, seedTenantID, sub.ID)
			return err == nil && got.Cursor == last.EventSeq
		})
		f.allAcked(sub.ID)
		for name, other := range subs {
			waitFor(t, 15*time.Second, name+" state", func() bool {
				d := f.delivery(other.ID)
				return d.State == devent.DeliveryRetrying && d.LastError != ""
			})
			if n := scalar[int64](f.ctx, t, f.store, `SELECT count(*) FROM agent_event_deliveries WHERE subscription_id=$1`, other.ID); n != 20 {
				t.Errorf("%s: %d deliveries stored, want 20", name, n)
			}
			if err := f.svc.Delete(f.as(), seedTenantID, other.ID); err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("replay after restarts", func(t *testing.T) {
		first := listenForPush(t, path("replay"), false)
		sub := f.subscribe(path("replay"))
		first.serve(sub.Delivery.Secret)
		var ids []string
		for range 5 {
			ids = append(ids, f.publish(f.tasks[0]))
		}
		first.want(ids...)
		first.close()
		for range 5 {
			ids = append(ids, f.publish(f.tasks[0]))
		}
		// The listener restarts and still acknowledges nothing.
		second := listenForPush(t, path("replay"), false)
		second.serve(sub.Delivery.Secret)
		second.want(ids...)

		// Now the pusher restarts, once cleanly and once by a crash.
		for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
			stopWorker(sig)
			ids = append(ids, f.publish(f.tasks[0]))
			stopWorker = f.startWorker()
			second.want(ids...)
		}
		second.close()
		third := listenForPush(t, path("replay"), true)
		third.serve(sub.Delivery.Secret)
		third.want(ids...)
		f.allAcked(sub.ID)
		third.wantNone(300 * time.Millisecond)
	})

	t.Run("an event committed late is not skipped", func(t *testing.T) {
		l := listenForPush(t, path("late"), true)
		sub := f.subscribe(path("late"))
		l.serve(sub.Delivery.Secret)
		late := devent.New(seedTenantID, "test.push", "task", f.tasks[0], "system", "system", nil)
		if err := f.store.InTx(f.ctx, func(tx context.Context) error {
			if err := f.publisher.Publish(tx, late); err != nil { // takes the lower sequence
				return err
			}
			eventID := f.publish(f.tasks[0])
			seq := l.want(eventID).EventSeq
			waitFor(t, 15*time.Second, "cursor", func() bool {
				got, err := f.repo.GetSubscription(f.ctx, seedTenantID, sub.ID)
				return err == nil && got.Cursor == seq
			})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		l.want(late.ID)
	})

	t.Run("nothing after pause, expiry, retarget, suspension or delete", func(t *testing.T) {
		l := listenForPush(t, path("stop"), true)
		sub := f.subscribe(path("stop"))
		l.serve(sub.Delivery.Secret)
		l.want(f.publish(f.tasks[0]))
		f.allAcked(sub.ID)

		update := func(in appagentevents.UpdateInput) *devent.Subscription {
			t.Helper()
			got, err := f.svc.Update(f.as(), seedTenantID, sub.ID, in)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		// Fan-out skips stopped subscriptions, so store a delivery directly: the
		// pusher itself must hold it back.
		insert := func() string {
			t.Helper()
			eventID := id.NewID()
			mustExec(f.ctx, t, f.store, `INSERT INTO agent_event_deliveries (id, subscription_id, tenant_id, event_seq, event_id, event_type, aggregate_type, aggregate_id, occurred_at)
				SELECT $1::uuid,$2::uuid,$3::uuid, max(event_seq)+1, $4::uuid,'test.push','task',$5, now() FROM agent_event_deliveries WHERE subscription_id=$2::uuid`,
				id.NewID(), sub.ID, seedTenantID, eventID, f.tasks[0])
			mustExec(f.ctx, t, f.store, `SELECT pg_notify($1, $2)`, postgres.AgentPushChannel, sub.ID)
			return eventID
		}
		paused, active := "paused", "active"
		update(appagentevents.UpdateInput{Status: &paused})
		pending := insert()
		l.wantNone(500 * time.Millisecond)
		waitFor(t, 5*time.Second, "stopped state", func() bool { return f.delivery(sub.ID).State == devent.DeliveryStopped })
		update(appagentevents.UpdateInput{Status: &active})
		l.want(pending)
		f.allAcked(sub.ID)

		mustExec(f.ctx, t, f.store, `UPDATE agent_event_subscriptions SET expires_at=now()-interval '1 second' WHERE id=$1`, sub.ID)
		pending = insert()
		l.wantNone(500 * time.Millisecond)
		mustExec(f.ctx, t, f.store, `UPDATE agent_event_subscriptions SET expires_at=now()+interval '1 day' WHERE id=$1`, sub.ID)
		l.want(pending)
		f.allAcked(sub.ID)

		mustExec(f.ctx, t, f.store, `UPDATE identities SET status='suspended' WHERE id=$1`, f.agent)
		pending = insert()
		l.wantNone(500 * time.Millisecond)
		mustExec(f.ctx, t, f.store, `UPDATE identities SET status='active' WHERE id=$1`, f.agent)
		l.want(pending)
		f.allAcked(sub.ID)

		// Same path, new secret: the old listener cannot authenticate.
		again := update(appagentevents.UpdateInput{Delivery: appagentevents.DeliveryPatch{Set: true,
			Target: &appagentevents.DeliveryInput{Type: "uds", Path: path("stop")}}})
		if again.Delivery.Secret == "" || again.Delivery.Secret == sub.Delivery.Secret {
			t.Error("re-targeting must issue a new secret")
		}
		insert()
		l.wantNone(500 * time.Millisecond)
		waitFor(t, 5*time.Second, "handshake error", func() bool {
			return strings.HasPrefix(f.delivery(sub.ID).LastError, "handshake failed")
		})
		if err := f.svc.Delete(f.as(), seedTenantID, sub.ID); err != nil {
			t.Fatal(err)
		}
		f.publish(f.tasks[0])
		l.wantNone(500 * time.Millisecond)
	})

	t.Run("a socket swapped for a symlink is refused", func(t *testing.T) {
		l := listenForPush(t, path("swap"), true)
		sub := f.subscribe(path("swap"))
		l.serve(sub.Delivery.Secret)
		l.want(f.publish(f.tasks[0]))
		l.close()
		outsidePath := filepath.Join(filepath.Dir(f.dir), "outside.sock")
		outside := listenForPush(t, outsidePath, true)
		outside.serve(sub.Delivery.Secret) // even with the right secret
		if err := os.Symlink(outsidePath, path("swap")); err != nil {
			t.Fatal(err)
		}
		f.publish(f.tasks[0])
		waitFor(t, 10*time.Second, "refusal", func() bool {
			return strings.Contains(f.delivery(sub.ID).LastError, "outside the allowed")
		})
		outside.wantNone(300 * time.Millisecond)
		if err := f.svc.Delete(f.as(), seedTenantID, sub.ID); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("two pushers do not both send", func(t *testing.T) {
		stopSecond := f.startWorker()
		l := listenForPush(t, path("two"), false)
		sub := f.subscribe(path("two"))
		l.serve(sub.Delivery.Secret)
		var ids []string
		for range 20 {
			ids = append(ids, f.publish(f.tasks[0]))
		}
		l.want(ids...)
		l.wantNone(3 * time.Second) // longer than the poll interval
		l.mu.Lock()
		if len(l.conns) != 1 {
			t.Errorf("%d connections, want 1", len(l.conns))
		}
		l.mu.Unlock()
		stopSecond(syscall.SIGTERM)
		if err := f.svc.Delete(f.as(), seedTenantID, sub.ID); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("nothing after losing view", func(t *testing.T) {
		l := listenForPush(t, path("view"), true)
		sub := f.subscribe(path("view"))
		l.serve(sub.Delivery.Secret)
		l.want(f.publish(f.tasks[0]), f.publish(f.tasks[1]))
		mustExec(f.ctx, t, f.store, `DELETE FROM memberships WHERE identity_id=$1 AND resource_id=$2`, f.agent, f.boards[0])
		hidden := f.publish(f.tasks[0])
		f.fannedOut(sub.ID, hidden)
		l.want(f.publish(f.tasks[1])) // the other board is still visible
		mustExec(f.ctx, t, f.store, `DELETE FROM memberships WHERE identity_id=$1`, f.agent)
		f.publish(f.tasks[1])
		l.wantNone(500 * time.Millisecond)
	})
}

func TestAgentSocketMigrationIsReversible(t *testing.T) {
	ctx, store := requireDatabase(t)
	columns := func() int64 {
		return scalar[int64](ctx, t, store, `SELECT count(*) FROM information_schema.columns
			WHERE table_name='agent_event_subscriptions' AND column_name LIKE 'delivery\_%'`)
	}
	before := columns()
	for _, step := range []struct {
		direction string
		want      int64
	}{{"down", 0}, {"up", before}} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000013_agent_event_socket_push."+step.direction+".sql"))
		if err != nil {
			t.Fatal(err)
		}
		mustExec(ctx, t, store, string(raw))
		if got := columns(); got != step.want {
			t.Errorf("after %s: %d delivery columns, want %d", step.direction, got, step.want)
		}
	}
	if before != 11 {
		t.Errorf("%d delivery columns, want 11", before)
	}
}
