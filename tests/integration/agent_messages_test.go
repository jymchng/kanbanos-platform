package integration

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

// messaging is a tenant of its own behind the real HTTP API.
type messaging struct {
	t      *testing.T
	ctx    context.Context
	store  *postgres.Store
	tenant string
	url    string
}

type agent struct {
	*messaging
	id    string
	token string
}

type message struct {
	ID     string `json:"id"`
	Seq    int64  `json:"seq"`
	Kind   string `json:"kind"`
	Sender struct {
		IdentityID string `json:"identity_id"`
	} `json:"sender"`
	ReplyTo       string          `json:"reply_to"`
	CorrelationID string          `json:"correlation_id"`
	Topic         string          `json:"topic"`
	TaskID        string          `json:"task_id"`
	Body          json.RawMessage `json:"body"`
}

type messagePage struct {
	Messages   []message `json:"messages"`
	NextCursor int64     `json:"next_cursor"`
	HasMore    bool      `json:"has_more"`
}

type receipt struct {
	ID         string `json:"id"`
	Recipients int    `json:"recipients"`
	Skipped    int    `json:"skipped"`
	Duplicate  bool   `json:"duplicate"`
}

// generous limits, for tests that are not about limits.
var noLimits = appagentmsg.Limits{RatePerMinute: 100000, Burst: 100000, Mailbox: 100000}

func newMessaging(t *testing.T, limits appagentmsg.Limits) *messaging {
	t.Helper()
	ctx, store := requireDatabase(t)
	runCtx, stop := context.WithCancel(ctx)
	listener := store.NewListener(quietLogger(), postgres.AgentMessagesChannel)
	go listener.Run(runCtx)
	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	tasks := apptask.NewService(postgres.NewTaskRepo(store), nil, nil, policies, postgres.NewOutboxPublisher(store), store, nil)
	svc := appagentmsg.NewService(postgres.NewAgentMessageRepo(store), policies, tasks, authSecret, appagentmsg.Options{
		Limits: limits, Wakeups: listener.AgentMessageWakeups, Stopping: runCtx.Done(),
	})
	srv := httptest.NewServer(httpserver.NewServer(httpserver.Config{AuthSecret: authSecret},
		httpserver.ServerDeps{Logger: quietLogger(), AgentMessages: svc}).Handler())
	t.Cleanup(func() {
		stop()
		srv.Close()
	})
	return (&messaging{t: t, ctx: ctx, store: store, url: srv.URL}).newTenant()
}

// newTenant returns the same server seen from a new, empty tenant.
func (m *messaging) newTenant() *messaging {
	other := *m
	other.tenant = id.NewID()
	mustExec(m.ctx, m.t, m.store, `INSERT INTO tenants (id, name, slug) VALUES ($1, 'Messaging test', $2)`, other.tenant, "msg-"+other.tenant)
	for role, permissions := range map[string]string{
		"worker": `["view","comment"]`, "viewer": `["view"]`,
	} {
		mustExec(m.ctx, m.t, m.store, `INSERT INTO roles (id, tenant_id, key, name, permissions) VALUES ($1,$2,$3,$3,$4::jsonb)`,
			id.NewID(), other.tenant, role, permissions)
	}
	m.t.Cleanup(func() {
		clean := context.Background()
		_, _ = m.store.Exec(clean, `DELETE FROM roles WHERE tenant_id=$1`, other.tenant)
		_, _ = m.store.Exec(clean, `DELETE FROM tenants WHERE id=$1`, other.tenant)
	})
	return &other
}

func (m *messaging) agent(username, role string) *agent {
	m.t.Helper()
	a := &agent{messaging: m, id: id.NewID()}
	// Not an agent profile: messaging works for every identity type.
	mustExec(m.ctx, m.t, m.store, `INSERT INTO identities (id, tenant_id, type, username, display_name) VALUES ($1,$2,'service_account',$3,$3)`,
		a.id, m.tenant, username)
	mustExec(m.ctx, m.t, m.store, `INSERT INTO memberships (id, tenant_id, identity_id, resource_type, role_keys) VALUES ($1,$2,$3,'tenant',$4::jsonb)`,
		id.NewID(), m.tenant, a.id, `["`+role+`"]`)
	a.token = a.newToken(time.Hour)
	return a
}

func (a *agent) newToken(ttl time.Duration) string {
	a.t.Helper()
	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: a.id, authx.ClaimTenant: a.tenant, authx.ClaimType: "service",
	}, ttl)
	if err != nil {
		a.t.Fatal(err)
	}
	return token
}

// do sends a request and decodes the data of a successful response into out.
// It is safe to call from other goroutines.
func (a *agent) do(method, path string, in, out any) int {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			a.t.Error(err)
			return 0
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(a.ctx, method, a.url+"/api/v1/agent"+path, body)
	if err != nil {
		a.t.Error(err)
		return 0
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Error(err)
		return 0
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		a.t.Error(err)
		return 0
	}
	if out != nil && resp.StatusCode < 300 {
		envelope := struct{ Data any }{out}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			a.t.Errorf("%s %s: %v in %s", method, path, err, raw)
		}
	}
	return resp.StatusCode
}

func (a *agent) want(status int, method, path string, in, out any) {
	a.t.Helper()
	if got := a.do(method, path, in, out); got != status {
		a.t.Fatalf("%s %s: status %d, want %d", method, path, got, status)
	}
}

type fields = map[string]any

func to(a *agent, body any, more ...fields) fields {
	f := fields{"to": fields{"identity_id": a.id}, "kind": "event", "body": body}
	for _, m := range more {
		for k, v := range m {
			f[k] = v
		}
	}
	return f
}

func (a *agent) send(f fields) receipt {
	a.t.Helper()
	var r receipt
	a.want(http.StatusCreated, "POST", "/messages", f, &r)
	return r
}

func (a *agent) receive(query string) messagePage {
	a.t.Helper()
	var p messagePage
	a.want(http.StatusOK, "GET", "/messages?"+query, nil, &p)
	return p
}

func (a *agent) publish(f fields) string {
	a.t.Helper()
	var e struct{ ID string }
	a.want(http.StatusOK, "PUT", "/endpoints", f, &e)
	return e.ID
}

func uds(host, path string) fields { return fields{"kind": "uds", "host_id": host, "address": path} }

func (a *agent) endpoints(query string) []string {
	a.t.Helper()
	var list []struct{ ID string }
	a.want(http.StatusOK, "GET", "/endpoints?"+query, nil, &list)
	ids := []string{}
	for _, e := range list {
		ids = append(ids, e.ID)
	}
	return ids
}

func TestAgentMessageReachesWaitingLongPollFast(t *testing.T) {
	m := newMessaging(t, noLimits)
	alice, bob := m.agent("alice", "worker"), m.agent("bob", "worker")
	waitFor(t, 20*time.Second, "the listener", func() bool {
		return scalar[bool](m.ctx, t, m.store, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname=current_database() AND query LIKE 'LISTEN "kanbanos_agent_messages"%')`)
	})
	for i := range 5 {
		type result struct {
			page messagePage
			at   time.Time
		}
		done := make(chan result, 1)
		go func() {
			var r result
			bob.do("GET", "/messages?wait_seconds=30", nil, &r.page)
			r.at = time.Now()
			done <- r
		}()
		time.Sleep(300 * time.Millisecond) // the poll is waiting now; its fallback read is seconds away
		start := time.Now()
		alice.send(to(bob, i))
		r := <-done
		latency := r.at.Sub(start)
		t.Logf("round %d: %s", i, latency)
		if len(r.page.Messages) != 1 || string(r.page.Messages[0].Body) != fmt.Sprint(i) {
			t.Fatalf("got %+v", r.page)
		}
		if latency >= 250*time.Millisecond {
			t.Errorf("the message took %s, want under 250ms", latency)
		}
		bob.want(http.StatusOK, "POST", "/messages/"+r.page.Messages[0].ID+"/ack", nil, nil)
	}
}

func TestAgentMessageRequestReplyAndRedelivery(t *testing.T) {
	m := newMessaging(t, noLimits)
	alice, bob, carol := m.agent("alice", "worker"), m.agent("bob", "worker"), m.agent("carol", "worker")

	// A forged sender in the request is ignored.
	request := alice.send(to(bob, fields{"question": "private"}, fields{
		"kind": "request", "correlation_id": "c1", "sender_id": carol.id, "sender": fields{"identity_id": carol.id},
	}))
	got := bob.receive("").Messages
	if len(got) != 1 || got[0].ID != request.ID || got[0].Sender.IdentityID != alice.id || got[0].CorrelationID != "c1" {
		t.Fatalf("bob got %+v, want alice's request", got)
	}
	// Nobody else can read or acknowledge it, not even its sender.
	for _, other := range []*agent{alice, carol} {
		if p := other.receive(""); len(p.Messages) != 0 {
			t.Errorf("another identity read %+v", p.Messages)
		}
		other.want(http.StatusNotFound, "POST", "/messages/"+request.ID+"/ack", nil, nil)
	}
	if again := bob.receive("").Messages; len(again) != 1 || again[0].ID != request.ID {
		t.Fatalf("got %+v, want the request again until it is acknowledged", again)
	}
	if after := bob.receive(fmt.Sprintf("cursor=%d", got[0].Seq)); len(after.Messages) != 0 {
		t.Errorf("the cursor did not skip the message: %+v", after)
	}

	bob.send(to(alice, "answer", fields{"kind": "reply", "reply_to": request.ID, "correlation_id": "c1"}))
	for range 2 { // idempotent
		bob.want(http.StatusOK, "POST", "/messages/"+request.ID+"/ack", nil, nil)
	}
	if p := bob.receive(""); len(p.Messages) != 0 {
		t.Errorf("an acknowledged message came back: %+v", p.Messages)
	}
	reply := alice.receive("wait_seconds=5").Messages
	if len(reply) != 1 || reply[0].Kind != "reply" || reply[0].ReplyTo != request.ID || string(reply[0].Body) != `"answer"` {
		t.Fatalf("alice got %+v, want bob's reply", reply)
	}

	// Subscriptions and webhooks are fed from domain_events.
	for _, table := range []string{"domain_events", "audit_events", "mcp_tool_invocations"} {
		if n := scalar[int64](m.ctx, t, m.store, `SELECT count(*) FROM `+table+` WHERE tenant_id=$1`, m.tenant); n != 0 {
			t.Errorf("messaging wrote %d rows to %s", n, table)
		}
	}
}

func TestAgentMessageTopicFanOut(t *testing.T) {
	limits := noLimits
	limits.Mailbox = 2
	m := newMessaging(t, limits)
	alice, bob, carol, dave := m.agent("alice", "worker"), m.agent("bob", "worker"), m.agent("carol", "viewer"), m.agent("dave", "worker")
	stranger := m.newTenant().agent("bob", "worker")
	for _, a := range []*agent{alice, bob, carol, stranger} {
		a.want(http.StatusOK, "PUT", "/topics/builds", nil, nil)
	}
	dave.want(http.StatusOK, "PUT", "/topics/deploys", nil, nil)
	topic := func(body any) fields {
		return fields{"to": fields{"topic": "builds"}, "kind": "event", "body": body}
	}

	if r := alice.send(topic(1)); r.Recipients != 2 || r.Skipped != 0 {
		t.Fatalf("got %+v, want two recipients", r)
	}
	for _, a := range []*agent{bob, carol} {
		if got := a.receive("").Messages; len(got) != 1 || got[0].Topic != "builds" {
			t.Errorf("a subscriber got %+v", got)
		}
	}
	for name, a := range map[string]*agent{"the sender": alice, "another topic": dave, "another tenant": stranger} {
		if got := a.receive("").Messages; len(got) != 0 {
			t.Errorf("%s got %+v", name, got)
		}
	}
	// One acknowledgement does not affect the other recipient.
	id := bob.receive("").Messages[0].ID
	bob.want(http.StatusOK, "POST", "/messages/"+id+"/ack", nil, nil)
	if len(carol.receive("").Messages) != 1 {
		t.Error("carol lost the message bob acknowledged")
	}
	// A full mailbox does not hold up the others.
	alice.send(topic(2))
	if r := alice.send(topic(3)); r.Recipients != 1 || r.Skipped != 1 {
		t.Errorf("got %+v, want carol skipped", r)
	}
	bob.want(http.StatusNoContent, "DELETE", "/topics/builds", nil, nil)
	if r := alice.send(topic(4)); r.Recipients != 0 || r.Skipped != 1 {
		t.Errorf("got %+v, want nobody but the full mailbox", r)
	}
}

func TestAgentMessageIdempotency(t *testing.T) {
	m := newMessaging(t, noLimits)
	alice, bob, carol := m.agent("alice", "worker"), m.agent("bob", "worker"), m.agent("carol", "worker")
	msg := to(bob, "once", fields{"idempotency_key": "k1"})

	var wg sync.WaitGroup
	var created atomic.Int32
	ids := make([]string, 10)
	for i := range ids {
		wg.Go(func() {
			var r receipt
			if alice.do("POST", "/messages", msg, &r) == http.StatusCreated {
				created.Add(1)
			}
			ids[i] = r.ID
		})
	}
	wg.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("resends returned different messages: %v", ids)
		}
	}
	if created.Load() != 1 || len(bob.receive("").Messages) != 1 {
		t.Errorf("%d messages created and %d delivered, want one", created.Load(), len(bob.receive("").Messages))
	}
	bob.want(http.StatusOK, "POST", "/messages/"+ids[0]+"/ack", nil, nil)
	alice.want(http.StatusOK, "POST", "/messages", msg, nil)
	if len(bob.receive("").Messages) != 0 {
		t.Error("a resend after the acknowledgement was delivered again")
	}
	alice.want(http.StatusConflict, "POST", "/messages", to(bob, "other", fields{"idempotency_key": "k1"}), nil)
	// Keys belong to their sender.
	carol.want(http.StatusCreated, "POST", "/messages", msg, nil)
}

func TestAgentMessageExpiryAndCleanup(t *testing.T) {
	m := newMessaging(t, noLimits)
	alice, bob := m.agent("alice", "worker"), m.agent("bob", "worker")
	short := alice.send(to(bob, "short", fields{"ttl_seconds": 1}))
	acked := alice.send(to(bob, "acked"))
	pending := alice.send(to(bob, "pending"))
	if n := len(bob.receive("").Messages); n != 3 {
		t.Fatalf("got %d messages, want 3", n)
	}
	time.Sleep(1200 * time.Millisecond)
	if got := bob.receive("").Messages; len(got) != 2 || got[0].ID != acked.ID {
		t.Errorf("got %+v, want the expired message gone", got)
	}
	bob.want(http.StatusOK, "POST", "/messages/"+acked.ID+"/ack", nil, nil)

	repo := postgres.NewAgentMessageRepo(m.store)
	left := func() []string {
		rows, err := m.store.Query(m.ctx, `SELECT id::text FROM agent_messages WHERE tenant_id=$1 ORDER BY created_at`, m.tenant)
		if err != nil {
			t.Fatal(err)
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if _, err := repo.PruneAgentMessages(m.ctx, time.Hour, 1000); err != nil {
		t.Fatal(err)
	}
	if got := left(); len(got) != 3 || got[0] != short.ID {
		t.Errorf("%v left, want everything inside the retention kept", got)
	}
	mustExec(m.ctx, t, m.store, `UPDATE agent_messages SET created_at = created_at - interval '2 hours' WHERE tenant_id=$1`, m.tenant)
	if _, err := repo.PruneAgentMessages(m.ctx, time.Hour, 1000); err != nil {
		t.Fatal(err)
	}
	if got := left(); len(got) != 1 || got[0] != pending.ID {
		t.Errorf("%v left, want only the pending message %s", got, pending.ID)
	}
}

func TestAgentMessageLimitsHoldUnderConcurrency(t *testing.T) {
	const attempts = 30
	count := func(send func(i int) int) (ok, limited int) {
		var wg sync.WaitGroup
		statuses := make([]int, attempts)
		for i := range statuses {
			wg.Go(func() { statuses[i] = send(i) })
		}
		wg.Wait()
		for _, status := range statuses {
			switch status {
			case http.StatusCreated:
				ok++
			case http.StatusTooManyRequests:
				limited++
			default:
				t.Errorf("unexpected status %d", status)
			}
		}
		return ok, limited
	}
	t.Run("sender rate", func(t *testing.T) {
		m := newMessaging(t, appagentmsg.Limits{RatePerMinute: 1, Burst: 5, Mailbox: 1000})
		alice, bob := m.agent("alice", "worker"), m.agent("bob", "worker")
		if ok, limited := count(func(i int) int { return alice.do("POST", "/messages", to(bob, i), nil) }); ok != 5 || limited != attempts-5 {
			t.Errorf("%d sent and %d refused, want a burst of 5", ok, limited)
		}
		bob.want(http.StatusCreated, "POST", "/messages", to(alice, "my own bucket"), nil)
		mustExec(m.ctx, t, m.store, `UPDATE agent_message_senders SET refilled_at = refilled_at - interval '1 minute' WHERE identity_id=$1`, alice.id)
		alice.want(http.StatusCreated, "POST", "/messages", to(bob, "refilled"), nil)
		alice.want(http.StatusTooManyRequests, "POST", "/messages", to(bob, "only one"), nil)
	})
	t.Run("mailbox", func(t *testing.T) {
		m := newMessaging(t, appagentmsg.Limits{RatePerMinute: 100000, Burst: 100000, Mailbox: 10})
		senders := []*agent{m.agent("s0", "worker"), m.agent("s1", "worker"), m.agent("s2", "worker")}
		bob := m.agent("bob", "worker")
		if ok, limited := count(func(i int) int { return senders[i%3].do("POST", "/messages", to(bob, i), nil) }); ok != 10 || limited != attempts-10 {
			t.Errorf("%d sent and %d refused, want 10 in the mailbox", ok, limited)
		}
		bob.want(http.StatusOK, "POST", "/messages/"+bob.receive("").Messages[0].ID+"/ack", nil, nil)
		senders[0].want(http.StatusCreated, "POST", "/messages", to(bob, "room again"), nil)
	})
}

// A reader that only moves its cursor forward must see every message, and each
// sender's messages in order, while several senders write at once. Topics and
// crossing senders also exercise the lock order.
func TestAgentMessageOrderWithConcurrentSenders(t *testing.T) {
	m := newMessaging(t, noLimits)
	agents := []*agent{m.agent("a", "worker"), m.agent("b", "worker"), m.agent("c", "worker"), m.agent("d", "worker")}
	for _, a := range agents {
		a.want(http.StatusOK, "PUT", "/topics/all", nil, nil)
	}
	const each = 25
	var wg sync.WaitGroup
	for _, a := range agents {
		wg.Go(func() {
			for i := range each {
				if status := a.do("POST", "/messages", fields{"to": fields{"topic": "all"}, "kind": "event", "body": i}, nil); status != http.StatusCreated {
					t.Errorf("send: status %d", status)
				}
			}
		})
	}
	for _, a := range agents {
		wg.Go(func() {
			next := map[string]int{}
			var cursor int64
			for total := 0; total < each*(len(agents)-1); {
				var p messagePage
				if a.do("GET", fmt.Sprintf("/messages?wait_seconds=10&limit=7&cursor=%d", cursor), nil, &p) != http.StatusOK || len(p.Messages) == 0 {
					t.Errorf("only %d messages arrived", total)
					return
				}
				for _, got := range p.Messages {
					if want := fmt.Sprint(next[got.Sender.IdentityID]); string(got.Body) != want {
						t.Errorf("got message %s of a sender, want %s", got.Body, want)
						return
					}
					next[got.Sender.IdentityID]++
					total++
				}
				cursor = p.NextCursor
			}
		})
	}
	wg.Wait()
}

func TestAgentEndpointRegistry(t *testing.T) {
	m := newMessaging(t, noLimits)
	alice, bob, viewer := m.agent("alice", "worker"), m.agent("bob", "worker"), m.agent("viewer", "viewer")
	stranger := m.newTenant().agent("alice", "worker")

	f := uds("host-1", "/run/bob/a.sock")
	f["session_label"], f["capabilities"] = "s1", []string{"go", "review"}
	first := bob.publish(f)
	f["address"] = "/run/bob/b.sock"
	if again := bob.publish(f); again != first {
		t.Errorf("the heartbeat made a new endpoint %s, want %s", again, first)
	}
	relay := bob.publish(fields{"kind": "relay", "host_id": "host-2"})
	own := alice.publish(uds("host-1", "/run/alice.sock"))
	viewer.want(http.StatusForbidden, "PUT", "/endpoints", uds("host-1", "/run/v.sock"), nil)

	for query, want := range map[string][]string{
		"":                             {first, relay, own},
		"identity_id=" + bob.id:        {first, relay},
		"username=alice":               {own},
		"host_id=host-1":               {first, own},
		"capability=review":            {first},
		"capability=rev":               {},
		"kind=relay":                   {relay},
		"username=bob&host_id=host-2":  {relay},
		"username=alice&capability=go": {},
	} {
		if got := viewer.endpoints(query); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("lookup %q: got %v, want %v", query, got, want)
		}
	}

	// Another tenant sees no address and can neither write to nor remove it.
	if got := stranger.endpoints("host_id=host-1"); len(got) != 0 {
		t.Errorf("another tenant sees %v", got)
	}
	toEndpoint := fields{"to": fields{"endpoint_id": first}, "kind": "event", "body": 1}
	stranger.want(http.StatusNotFound, "POST", "/messages", toEndpoint, nil)
	stranger.want(http.StatusNotFound, "POST", "/messages", to(bob, 1), nil)
	stranger.want(http.StatusNotFound, "DELETE", "/endpoints/"+first, nil, nil)
	stranger.want(http.StatusNotFound, "POST", "/tickets", fields{"endpoint_id": first}, nil)
	alice.want(http.StatusNotFound, "DELETE", "/endpoints/"+first, nil, nil)

	// A message for one endpoint is left out for the identity's other session.
	alice.send(toEndpoint)
	alice.send(to(bob, 2))
	if got := bob.receive("endpoint_id=" + relay).Messages; len(got) != 1 || string(got[0].Body) != "2" {
		t.Errorf("the other session got %+v", got)
	}
	if got := bob.receive("endpoint_id=" + first).Messages; len(got) != 2 {
		t.Errorf("the addressed session got %+v", got)
	}

	mustExec(m.ctx, t, m.store, `UPDATE agent_endpoints SET expires_at = now() WHERE id=$1`, first)
	if got := alice.endpoints("identity_id=" + bob.id); fmt.Sprint(got) != fmt.Sprint([]string{relay}) {
		t.Errorf("got %v after the lease expired, want only %s", got, relay)
	}
	alice.want(http.StatusNotFound, "POST", "/messages", toEndpoint, nil)
	alice.want(http.StatusNotFound, "POST", "/tickets", fields{"endpoint_id": first}, nil)
	if renewed := bob.publish(f); renewed != first {
		t.Errorf("renewing an expired lease changed the id to %s", renewed)
	}
	bob.want(http.StatusNoContent, "DELETE", "/endpoints/"+first, nil, nil)
	if got := alice.endpoints("identity_id=" + bob.id); len(got) != 1 {
		t.Errorf("got %v after the endpoint was withdrawn", got)
	}

	// The cap on live endpoints holds under concurrent registrations.
	var wg sync.WaitGroup
	for i := range appagentmsg.MaxLiveEndpoints + 10 {
		wg.Go(func() {
			bob.do("PUT", "/endpoints", fields{"kind": "relay", "host_id": "many", "session_label": fmt.Sprint(i)}, nil)
		})
	}
	wg.Wait()
	if n := len(alice.endpoints("limit=200&identity_id=" + bob.id)); n != appagentmsg.MaxLiveEndpoints {
		t.Errorf("%d live endpoints, want %d", n, appagentmsg.MaxLiveEndpoints)
	}
}

func TestAgentTicketsOverHTTP(t *testing.T) {
	m := newMessaging(t, noLimits)
	alice, bob, carol := m.agent("alice", "worker"), m.agent("bob", "worker"), m.agent("carol", "worker")
	endpoint, other := bob.publish(uds("h", "/run/a.sock")), carol.publish(uds("h", "/run/c.sock"))
	var issued struct{ Ticket string }
	alice.want(http.StatusCreated, "POST", "/tickets", fields{"endpoint_id": endpoint}, &issued)

	var verified struct {
		Sender struct {
			IdentityID string `json:"identity_id"`
			Username   string `json:"username"`
		} `json:"sender"`
	}
	check := fields{"endpoint_id": endpoint, "ticket": issued.Ticket}
	bob.want(http.StatusOK, "POST", "/tickets/verify", check, &verified)
	if verified.Sender.IdentityID != alice.id || verified.Sender.Username != "alice" {
		t.Errorf("verified %+v, want alice", verified)
	}
	carol.want(http.StatusForbidden, "POST", "/tickets/verify", check, nil)
	carol.want(http.StatusForbidden, "POST", "/tickets/verify", fields{"endpoint_id": other, "ticket": issued.Ticket}, nil)
	bob.want(http.StatusForbidden, "POST", "/tickets/verify", fields{"endpoint_id": endpoint, "ticket": alice.token}, nil)

	impostor := *alice
	impostor.token = issued.Ticket
	impostor.want(http.StatusUnauthorized, "GET", "/messages", nil, nil)

	mustExec(m.ctx, t, m.store, `UPDATE memberships SET role_keys='["viewer"]' WHERE identity_id=$1`, alice.id)
	bob.want(http.StatusForbidden, "POST", "/tickets/verify", check, nil)
}

func TestAgentMessagePermissions(t *testing.T) {
	m := newMessaging(t, noLimits)
	alice, viewer, outsider := m.agent("alice", "worker"), m.agent("viewer", "viewer"), m.agent("outsider", "worker")
	mustExec(m.ctx, t, m.store, `DELETE FROM memberships WHERE identity_id=$1`, outsider.id)
	viewer.want(http.StatusForbidden, "POST", "/messages", to(alice, 1), nil)
	outsider.want(http.StatusForbidden, "GET", "/messages", nil, nil)

	workspace, task := id.NewID(), id.NewID()
	mustExec(m.ctx, t, m.store, `INSERT INTO workspaces (id, tenant_id, name, slug) VALUES ($1,$2,'w','w')`, workspace, m.tenant)
	mustExec(m.ctx, t, m.store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id)
		VALUES ($1,$2,$3,1,'task','t','w',1,'open','x')`, task, m.tenant, workspace)
	alice.send(to(viewer, "about the task", fields{"task_id": task}))
	if got := viewer.receive("").Messages; len(got) != 1 || got[0].TaskID != task {
		t.Errorf("got %+v, want the task link", got)
	}
	alice.want(http.StatusNotFound, "POST", "/messages", to(viewer, 1, fields{"task_id": id.NewID()}), nil)
	stranger := m.newTenant()
	mallory, victim := stranger.agent("mallory", "worker"), stranger.agent("victim", "worker")
	mallory.want(http.StatusNotFound, "POST", "/messages", to(victim, 1, fields{"task_id": task}), nil)
	// A deny rule on viewing tasks blocks the link and nothing else.
	mustExec(m.ctx, t, m.store, `INSERT INTO policy_rules (id, tenant_id, key, effect, actions, resource_type, condition)
		VALUES ($1,$2,'no-tasks','deny','["view"]','task','identity_type_is')`, id.NewID(), m.tenant)
	t.Cleanup(func() {
		_, _ = m.store.Exec(context.Background(), `DELETE FROM policy_rules WHERE tenant_id=$1`, m.tenant)
	})
	alice.want(http.StatusForbidden, "POST", "/messages", to(viewer, 1, fields{"task_id": task}), nil)
	alice.send(to(viewer, "no task"))
}

func TestAgentMessageStream(t *testing.T) {
	m := newMessaging(t, noLimits)
	alice, bob := m.agent("alice", "worker"), m.agent("bob", "worker")
	alice.send(to(bob, "waiting"))

	// open returns a function that reads the next event's name and data.
	open := func(token string) func() (string, string) {
		ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
		t.Cleanup(cancel)
		req, err := http.NewRequestWithContext(ctx, "GET", m.url+"/api/v1/agent/messages/stream", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Last-Event-ID", "999")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		lines := bufio.NewScanner(resp.Body)
		return func() (event, data string) {
			t.Helper()
			for lines.Scan() {
				if v, ok := strings.CutPrefix(lines.Text(), "event: "); ok {
					event = v
				}
				if v, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
					return event, v
				}
			}
			t.Fatalf("the stream ended: %v", lines.Err())
			return "", ""
		}
	}
	next := open(bob.token)
	if event, data := next(); event != "message" || !strings.Contains(data, `"waiting"`) {
		t.Fatalf("got %s %s, want the message sent earlier", event, data)
	}
	alice.send(to(bob, "live"))
	if event, data := next(); event != "message" || !strings.Contains(data, `"live"`) {
		t.Fatalf("got %s %s, want the new message", event, data)
	}
	// Nothing was acknowledged, so a new stream starts over.
	next = open(bob.newToken(time.Second))
	for _, want := range []string{`"waiting"`, `"live"`} {
		if _, data := next(); !strings.Contains(data, want) {
			t.Fatalf("got %s, want %s again", data, want)
		}
	}
	// The stream does not outlive its token.
	time.Sleep(2500 * time.Millisecond)
	alice.send(to(bob, "late"))
	if event, data := next(); event != "error" || !strings.Contains(data, "unauthorized") {
		t.Errorf("got %s %s, want the stream to end with its token", event, data)
	}
}

// The down migration must undo the up migration completely, and up must apply
// again afterwards. It runs in a transaction that is rolled back.
func TestAgentMessagingMigrationIsReversible(t *testing.T) {
	ctx, _ := requireDatabase(t)
	conn, err := pgx.Connect(ctx, databaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	for _, step := range []struct {
		direction string
		tables    int
	}{{"down", 0}, {"up", 6}, {"down", 0}} {
		sql, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000014_agent_messaging."+step.direction+".sql"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("%s: %v", step.direction, err)
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_class WHERE relkind='r' AND relname IN ('agent_endpoints',
			'agent_topic_subscriptions','agent_message_senders','agent_mailboxes','agent_messages','agent_message_deliveries')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != step.tables {
			t.Errorf("%d tables after %s, want %d", n, step.direction, step.tables)
		}
	}
}
