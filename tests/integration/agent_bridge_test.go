package integration

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kanbanos/platform/internal/bridge"
)

type bridged struct {
	*agent
	srv  *bridge.Server
	conn *bridge.Conn
	stop func()
}

// bridgeFor runs a bridge for the agent and connects to it.
func bridgeFor(a *agent, dir, host string) *bridged {
	a.t.Helper()
	path := filepath.Join(dir, a.id+".sock")
	b := &bridged{agent: a, srv: bridge.NewServer(bridge.Config{
		Client: bridge.NewClient(a.url+"/api/v1", a.token), Logger: quietLogger(), HostID: host, SocketPath: path,
	})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- b.srv.Run(ctx) }()
	stopped := false
	b.stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		if err := <-done; err != nil {
			a.t.Errorf("bridge: %v", err)
		}
	}
	a.t.Cleanup(b.stop)
	waitFor(a.t, 10*time.Second, "the bridge", func() bool { return b.srv.EndpointID() != "" })
	nc, err := net.Dial("unix", path)
	if err != nil {
		a.t.Fatal(err)
	}
	a.t.Cleanup(func() { _ = nc.Close() })
	b.conn = bridge.NewConn(nc)
	return b
}

func (b *bridged) call(f bridge.Frame, out any) {
	b.t.Helper()
	f.ID = "1"
	if err := b.conn.Write(f, 5*time.Second); err != nil {
		b.t.Fatal(err)
	}
	_ = b.conn.NetConn().SetReadDeadline(time.Now().Add(40 * time.Second))
	answer, err := b.conn.Read(bridge.MaxReplyFrame)
	if err != nil {
		b.t.Fatal(err)
	}
	if answer.Error != nil {
		b.t.Fatalf("%s: %+v", f.Op, answer.Error)
	}
	if out != nil {
		if err := json.Unmarshal(answer.Result, out); err != nil {
			b.t.Fatal(err)
		}
	}
}

// pass sends a message and returns it as the recipient reads and
// acknowledges it.
func (b *bridged) pass(to *bridged, f bridge.Frame) (path string, got bridge.Entry) {
	b.t.Helper()
	var sent struct{ ID, Path string }
	f.Op, f.To, f.Body = bridge.OpSend, &bridge.Target{IdentityID: to.id}, json.RawMessage(`{"n":"<1>"}`)
	b.call(f, &sent)
	var page struct{ Messages []bridge.Entry }
	to.call(bridge.Frame{Op: bridge.OpReceive, WaitSeconds: 30}, &page)
	if len(page.Messages) != 1 || page.Messages[0].Msg.ID != sent.ID || page.Messages[0].Msg.Sender.IdentityID != b.id ||
		string(page.Messages[0].Msg.Body) != string(f.Body) {
		b.t.Fatalf("received %+v, want message %s", page.Messages, sent.ID)
	}
	to.call(bridge.Frame{Op: bridge.OpAck, MessageID: sent.ID}, nil)
	return sent.Path, page.Messages[0]
}

// TestAgentBridges runs bridges against the real API: tickets, leases and
// mailboxes are KanbanOS's own. It also reports what the direct path saves.
func TestAgentBridges(t *testing.T) {
	m := newMessaging(t, noLimits)
	dir, err := os.MkdirTemp("", "kb") // t.TempDir is too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	alice := bridgeFor(m.agent("alice", "worker"), dir, "host-1")
	bob := bridgeFor(m.agent("bob", "worker"), dir, "host-1")
	carol := bridgeFor(m.agent("carol", "worker"), dir, "host-2")

	roundTrip := func(with *bridged, want string) time.Duration {
		t.Helper()
		var times []time.Duration
		for range 50 {
			start := time.Now()
			path, request := alice.pass(with, bridge.Frame{Kind: "request", CorrelationID: "c1"})
			back, reply := with.pass(alice, bridge.Frame{Kind: "reply", ReplyTo: request.Msg.ID, CorrelationID: "c1"})
			times = append(times, time.Since(start))
			if path != want || back != want || reply.Msg.ReplyTo == nil || *reply.Msg.ReplyTo != request.Msg.ID {
				t.Fatalf("paths %s and %s, reply %+v; want %s", path, back, reply.Msg, want)
			}
		}
		slices.Sort(times)
		t.Logf("%s request and reply, 50 times: median %s, p95 %s", want, times[25], times[47])
		return times[25]
	}
	direct, relayed := roundTrip(bob, "direct"), roundTrip(carol, "relay")
	if direct >= relayed {
		t.Errorf("the direct path (%s) is not faster than the relay (%s)", direct, relayed)
	}
	stored := scalar[int64](m.ctx, t, m.store, `SELECT count(*) FROM agent_messages WHERE tenant_id=$1`, m.tenant)
	if stored != 100 {
		t.Errorf("the server stored %d messages, want the 100 relayed ones", stored)
	}

	// Bob's bridge accepts a message and stops before bob handled it.
	var sent struct{ ID, Path string }
	alice.call(bridge.Frame{Op: bridge.OpSend, Kind: "event", To: &bridge.Target{IdentityID: bob.id}, Body: json.RawMessage(`1`)}, &sent)
	if sent.Path != "direct" {
		t.Fatalf("sent by %s, want direct", sent.Path)
	}
	bob.stop()
	if got := alice.endpoints("identity_id=" + bob.id); len(got) != 0 {
		t.Errorf("a stopped bridge is still published: %v", got)
	}
	bob = bridgeFor(bob.agent, dir, "host-1")
	var page struct{ Messages []bridge.Entry }
	bob.call(bridge.Frame{Op: bridge.OpReceive, WaitSeconds: 30}, &page)
	if len(page.Messages) != 1 || page.Messages[0].Msg.ID != sent.ID || page.Messages[0].Path != "relay" {
		t.Fatalf("received %+v, want message %s through the relay", page.Messages, sent.ID)
	}
	bob.call(bridge.Frame{Op: bridge.OpAck, MessageID: sent.ID}, nil)
	waitFor(t, 10*time.Second, "the acknowledgement", func() bool {
		var p messagePage
		return bob.do(http.MethodGet, "/messages", nil, &p) == http.StatusOK && len(p.Messages) == 0
	})
}
