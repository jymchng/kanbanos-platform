package agentmsg

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

const secret = "test-secret"

var (
	tenant, otherTenant = id.NewID(), id.NewID()
	alice, bob, carol   = id.NewID(), id.NewID(), id.NewID()
	bobEndpoint         = id.NewID()
	bobOtherEndpoint    = id.NewID()
	forbiddenTask       = id.NewID()
)

// fakeRepo keeps just enough state for the service's own rules. Everything the
// database enforces is covered by tests/integration/agent_messages_test.go.
type fakeRepo struct {
	Repository
	sent      []SendParams
	pending   chan []dmsg.Message
	endpoints map[string]string // live endpoint id -> owner
	inactive  map[string]bool
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		pending:   make(chan []dmsg.Message, 10),
		endpoints: map[string]string{bobEndpoint: bob, bobOtherEndpoint: bob},
		inactive:  map[string]bool{},
	}
}

func (r *fakeRepo) UpsertEndpoint(_ context.Context, e *dmsg.Endpoint, lease time.Duration, _ int) (*dmsg.Endpoint, error) {
	e.ExpiresAt = e.RenewedAt.Add(lease)
	return e, nil
}

func (r *fakeRepo) GetLiveEndpoint(_ context.Context, tenantID, endpointID string) (*dmsg.Endpoint, error) {
	owner, ok := r.endpoints[endpointID]
	if !ok || tenantID != tenant {
		return nil, apperrors.NotFound("endpoint not found")
	}
	return &dmsg.Endpoint{ID: endpointID, TenantID: tenantID, IdentityID: owner}, nil
}

func (r *fakeRepo) ActiveParty(_ context.Context, _, identityID string) (*dmsg.Party, error) {
	if r.inactive[identityID] {
		return nil, apperrors.NotFound("identity not found")
	}
	return &dmsg.Party{IdentityID: identityID}, nil
}

func (r *fakeRepo) Send(_ context.Context, p SendParams) (*dmsg.Receipt, error) {
	r.sent = append(r.sent, p)
	return &dmsg.Receipt{ID: p.ID}, nil
}

func (r *fakeRepo) ListPending(context.Context, string, string, string, int64, int) ([]dmsg.Message, error) {
	select {
	case m := <-r.pending:
		return m, nil
	default:
		return nil, nil
	}
}

// grants maps an identity to its allowed actions; absent means all.
type grants map[string][]string

func (g grants) Authorize(ctx context.Context, action, _ string, _ dpolicy.Resource) dpolicy.Decision {
	idn, _ := appctx.IdentityFrom(ctx)
	allowed, limited := g[idn.ID]
	return dpolicy.Decision{Allowed: !limited || strings.Contains(strings.Join(allowed, " "), action), Reason: "no role grants it"}
}

type taskViewer struct{}

func (taskViewer) RequireView(_ context.Context, _, taskID string) error {
	if taskID == forbiddenTask {
		return apperrors.Forbidden("forbidden")
	}
	return nil
}

func as(identityID, tenantID string) context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: identityID, TenantID: tenantID, Type: appctx.ActorAgent})
}

func wantCode(t *testing.T, err error, code apperrors.Code) {
	t.Helper()
	if !apperrors.Is(err, code) {
		t.Errorf("got error %v, want code %s", err, code)
	}
}

func TestPublishValidatesAddressShape(t *testing.T) {
	svc := NewService(newFakeRepo(), grants{}, taskViewer{}, secret, Options{})
	valid := PublishInput{Kind: dmsg.EndpointUDS, Address: "/" + strings.Repeat("a", MaxSocketPath-1), HostID: "host-1"}
	if _, err := svc.Publish(as(bob, tenant), valid); err != nil {
		t.Fatalf("a path of %d bytes: %v", MaxSocketPath, err)
	}
	for name, change := range map[string]func(*PublishInput){
		"too long":          func(in *PublishInput) { in.Address += "a" },
		"multi-byte length": func(in *PublishInput) { in.Address = "/" + strings.Repeat("é", 54) },
		"relative":          func(in *PublishInput) { in.Address = "run/a.sock" },
		"abstract":          func(in *PublishInput) { in.Address = "@name" },
		"empty":             func(in *PublishInput) { in.Address = "" },
		"root":              func(in *PublishInput) { in.Address = "/" },
		"dot segments":      func(in *PublishInput) { in.Address = "/run/../etc/x" },
		"trailing slash":    func(in *PublishInput) { in.Address = "/run/" },
		"NUL":               func(in *PublishInput) { in.Address = "/run/a\x00b" },
		"newline":           func(in *PublishInput) { in.Address = "/run/a\nb" },
		"invalid UTF-8":     func(in *PublishInput) { in.Address = "/run/\xff" },
		"unknown kind":      func(in *PublishInput) { in.Kind = "tcp" },
		"relay address":     func(in *PublishInput) { in.Kind = dmsg.EndpointRelay },
		"no host":           func(in *PublishInput) { in.HostID = "" },
		"short lease":       func(in *PublishInput) { in.LeaseSeconds = 1 },
		"long lease":        func(in *PublishInput) { in.LeaseSeconds = 3600 },
		"bad capability":    func(in *PublishInput) { in.Capabilities = []string{""} },
		"many capabilities": func(in *PublishInput) { in.Capabilities = make([]string, MaxCapabilities+1) },
	} {
		t.Run(name, func(t *testing.T) {
			in := valid
			change(&in)
			_, err := svc.Publish(as(bob, tenant), in)
			wantCode(t, err, apperrors.CodeValidation)
		})
	}
}

func TestSendValidatesInput(t *testing.T) {
	repo := newFakeRepo()
	svc := NewService(repo, grants{carol: {"view"}}, taskViewer{}, secret, Options{})
	valid := SendInput{To: Target{IdentityID: bob}, Kind: dmsg.KindRequest, Body: json.RawMessage(`{"a": 1}`)}
	largest := json.RawMessage(`"` + strings.Repeat("x", MaxBodyBytes-2) + `"`)

	in := valid
	in.Body = largest
	if _, err := svc.Send(as(alice, tenant), in); err != nil {
		t.Fatalf("a body of exactly %d bytes: %v", MaxBodyBytes, err)
	}
	if got := repo.sent[0]; got.SenderID != alice || got.TenantID != tenant || got.TTL != DefaultTTL {
		t.Errorf("sent %s/%s ttl %s, want the caller's identity and the default ttl", got.TenantID, got.SenderID, got.TTL)
	}
	_, err := svc.Send(as(carol, tenant), valid)
	wantCode(t, err, apperrors.CodeForbidden)
	_, err = svc.Send(context.Background(), valid)
	wantCode(t, err, apperrors.CodeUnauthorized)
	in = valid
	in.TaskID = forbiddenTask
	_, err = svc.Send(as(alice, tenant), in)
	wantCode(t, err, apperrors.CodeForbidden)

	for name, change := range map[string]func(*SendInput){
		"no target":         func(in *SendInput) { in.To = Target{} },
		"two targets":       func(in *SendInput) { in.To.Topic = "news" },
		"bad identity":      func(in *SendInput) { in.To.IdentityID = "bob" },
		"bad topic":         func(in *SendInput) { in.To = Target{Topic: "a b"} },
		"unknown kind":      func(in *SendInput) { in.Kind = "shout" },
		"reply to nothing":  func(in *SendInput) { in.Kind = dmsg.KindReply },
		"no body":           func(in *SendInput) { in.Body = nil },
		"body too large":    func(in *SendInput) { in.Body = json.RawMessage(`"x` + string(largest[1:])) },
		"body not JSON":     func(in *SendInput) { in.Body = json.RawMessage(`{private`) },
		"body not UTF-8":    func(in *SendInput) { in.Body = json.RawMessage("\"private\xff\"") },
		"negative ttl":      func(in *SendInput) { in.TTLSeconds = -1 },
		"ttl too long":      func(in *SendInput) { in.TTLSeconds = int(MaxTTL.Seconds()) + 1 },
		"long key":          func(in *SendInput) { in.IdempotencyKey = strings.Repeat("k", 129) },
		"control character": func(in *SendInput) { in.CorrelationID = "a\nb" },
	} {
		t.Run(name, func(t *testing.T) {
			in := valid
			change(&in)
			before := len(repo.sent)
			_, err := svc.Send(as(alice, tenant), in)
			wantCode(t, err, apperrors.CodeValidation)
			if err != nil && strings.Contains(err.Error(), "private") {
				t.Errorf("the error quotes the body: %v", err)
			}
			if len(repo.sent) != before {
				t.Error("the message was stored")
			}
		})
	}
}

func TestRequestHashIgnoresFormattingOnly(t *testing.T) {
	repo := newFakeRepo()
	svc := NewService(repo, grants{}, taskViewer{}, secret, Options{})
	for _, body := range []string{`{"a":1}`, `{ "a": 1 }`, `{"a":2}`} {
		if _, err := svc.Send(as(alice, tenant), SendInput{To: Target{IdentityID: bob}, Kind: dmsg.KindEvent, Body: json.RawMessage(body)}); err != nil {
			t.Fatal(err)
		}
	}
	if repo.sent[0].RequestHash != repo.sent[1].RequestHash || repo.sent[0].RequestHash == repo.sent[2].RequestHash {
		t.Error("the request hash must depend on the content of the body and not on its whitespace")
	}
}

func TestReceiveWaits(t *testing.T) {
	message := []dmsg.Message{{ID: id.NewID(), Seq: 4}}
	type result struct {
		page *MessagePage
		err  error
	}
	receive := func(svc *Service, ctx context.Context, wait time.Duration) <-chan result {
		done := make(chan result, 1)
		go func() {
			page, err := svc.Receive(ctx, ReceiveInput{Wait: wait})
			done <- result{page, err}
		}()
		return done
	}
	get := func(t *testing.T, done <-chan result) result {
		t.Helper()
		select {
		case r := <-done:
			return r
		case <-time.After(3 * time.Second): // below the 5 s fallback poll
			t.Fatal("receive did not return")
			return result{}
		}
	}

	t.Run("wake-up", func(t *testing.T) {
		repo, wake, registered := newFakeRepo(), make(chan struct{}, 1), make(chan string, 1)
		unregistered := make(chan struct{})
		svc := NewService(repo, grants{}, taskViewer{}, secret, Options{Wakeups: func(identityID string) (<-chan struct{}, func()) {
			registered <- identityID
			return wake, func() { close(unregistered) }
		}})
		done := receive(svc, as(bob, tenant), MaxWait)
		if got := <-registered; got != bob {
			t.Errorf("waiting for %s, want the caller", got)
		}
		repo.pending <- message
		wake <- struct{}{}
		if r := get(t, done); r.err != nil || len(r.page.Messages) != 1 || r.page.NextCursor != 4 {
			t.Errorf("got %+v, %v", r.page, r.err)
		}
		<-unregistered
	})
	t.Run("time limit", func(t *testing.T) {
		svc := NewService(newFakeRepo(), grants{}, taskViewer{}, secret, Options{})
		if r := get(t, receive(svc, as(bob, tenant), 20*time.Millisecond)); r.err != nil || r.page.Messages == nil || len(r.page.Messages) != 0 {
			t.Errorf("got %+v, %v, want an empty page", r.page, r.err)
		}
	})
	t.Run("shutdown", func(t *testing.T) {
		stopping := make(chan struct{})
		svc := NewService(newFakeRepo(), grants{}, taskViewer{}, secret, Options{Stopping: stopping})
		done := receive(svc, as(bob, tenant), MaxWait)
		close(stopping)
		if r := get(t, done); r.err != nil {
			t.Error(r.err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		svc := NewService(newFakeRepo(), grants{}, taskViewer{}, secret, Options{})
		ctx, cancel := context.WithCancel(as(bob, tenant))
		done := receive(svc, ctx, MaxWait)
		cancel()
		if r := get(t, done); r.err == nil {
			t.Error("want the context's error")
		}
	})
}

func TestTickets(t *testing.T) {
	repo, permissions := newFakeRepo(), grants{}
	svc := NewService(repo, permissions, taskViewer{}, secret, Options{})
	now := time.Now()
	svc.now = func() time.Time { return now }

	issued, err := svc.IssueTicket(as(alice, tenant), bobEndpoint)
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.VerifyTicket(as(bob, tenant), bobEndpoint, issued.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	if got.Sender.IdentityID != alice || got.EndpointID != bobEndpoint || got.TicketID == "" {
		t.Errorf("verified %+v, want alice for bob's endpoint", got)
	}

	refused := func(name string, ctx context.Context, endpointID, ticket string) {
		t.Helper()
		if _, err := svc.VerifyTicket(ctx, endpointID, ticket); !apperrors.Is(err, apperrors.CodeForbidden) {
			t.Errorf("%s: got %v, want forbidden", name, err)
		}
	}
	refused("not the owner", as(carol, tenant), bobEndpoint, issued.Ticket)
	refused("the sender itself", as(alice, tenant), bobEndpoint, issued.Ticket)
	refused("another endpoint of the owner", as(bob, tenant), bobOtherEndpoint, issued.Ticket)
	refused("another tenant", as(bob, otherTenant), bobEndpoint, issued.Ticket)
	refused("empty", as(bob, tenant), bobEndpoint, "")

	// Every changed character must break the ticket. The last one also encodes
	// padding bits, so it is left out.
	for i := range len(issued.Ticket) - 1 {
		c := byte('A')
		if issued.Ticket[i] == c {
			c = 'B'
		}
		refused("changed character", as(bob, tenant), bobEndpoint, issued.Ticket[:i]+string(c)+issued.Ticket[i+1:])
	}
	foreign, err := NewService(repo, grants{}, taskViewer{}, "another-secret", Options{}).IssueTicket(as(alice, tenant), bobEndpoint)
	if err != nil {
		t.Fatal(err)
	}
	refused("another secret", as(bob, tenant), bobEndpoint, foreign.Ticket)

	repo.inactive[alice] = true
	refused("deactivated sender", as(bob, tenant), bobEndpoint, issued.Ticket)
	delete(repo.inactive, alice)
	permissions[alice] = []string{"view"}
	refused("sender lost its permission", as(bob, tenant), bobEndpoint, issued.Ticket)
	_, err = svc.IssueTicket(as(alice, tenant), bobEndpoint)
	wantCode(t, err, apperrors.CodeForbidden)
	delete(permissions, alice)

	delete(repo.endpoints, bobEndpoint)
	refused("endpoint gone", as(bob, tenant), bobEndpoint, issued.Ticket)
	_, err = svc.IssueTicket(as(alice, tenant), bobEndpoint)
	wantCode(t, err, apperrors.CodeNotFound)
	repo.endpoints[bobEndpoint] = bob

	if _, err := svc.VerifyTicket(as(bob, tenant), bobEndpoint, issued.Ticket); err != nil {
		t.Errorf("the ticket must be valid again: %v", err)
	}
	now = now.Add(TicketTTL)
	refused("expired", as(bob, tenant), bobEndpoint, issued.Ticket)
}

// A ticket must never work as a login token, nor a login token as a ticket,
// even if one is reshaped into the format of the other.
func TestTicketsAndLoginTokensAreNotInterchangeable(t *testing.T) {
	svc := NewService(newFakeRepo(), grants{}, taskViewer{}, secret, Options{})
	issued, err := svc.IssueTicket(as(alice, tenant), bobEndpoint)
	if err != nil {
		t.Fatal(err)
	}
	signed, sig, _ := strings.Cut(issued.Ticket, ".")
	payload := strings.TrimPrefix(signed, ticketPrefix)
	for _, token := range []string{issued.Ticket, signed + "." + payload + "." + sig, ticketPrefix + "." + payload + "." + sig} {
		if _, err := authx.ParseToken([]byte(secret), token); err == nil {
			t.Errorf("%q was accepted as a login token", token)
		}
	}

	login, err := authx.IssueToken([]byte(secret), map[string]any{
		"id": "x", "tenant": tenant, "sender": alice, "endpoint": bobEndpoint, "owner": bob,
		authx.ClaimSub: alice, authx.ClaimTenant: tenant,
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(login, ".")
	for _, ticket := range []string{login, ticketPrefix + login, ticketPrefix + parts[1] + "." + parts[2]} {
		if _, err := svc.VerifyTicket(as(bob, tenant), bobEndpoint, ticket); err == nil {
			t.Errorf("%q was accepted as a ticket", ticket)
		}
	}
	if string(svc.tickets.key) == secret {
		t.Error("tickets must not be signed with the login secret itself")
	}
}

func TestLimitsFromEnv(t *testing.T) {
	t.Setenv("AGENT_MESSAGE_RATE_PER_MINUTE", "7")
	t.Setenv("AGENT_MESSAGE_BURST", "-1")
	t.Setenv("AGENT_MAILBOX_LIMIT", "many")
	want := Limits{RatePerMinute: 7, Burst: DefaultLimits.Burst, Mailbox: DefaultLimits.Mailbox}
	if got := LimitsFromEnv(); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
