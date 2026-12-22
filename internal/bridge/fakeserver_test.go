package bridge

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
)

// fakeKanbanOS is an in-memory stand-in for the parts of the REST API the
// bridge uses: identity, endpoint registry, mailbox, acknowledgements and
// tickets. It counts what reached it, which is how tests tell a direct
// delivery (never sent) from a relayed one.
type fakeKanbanOS struct {
	t   testing.TB
	srv *httptest.Server

	mu         sync.Mutex
	identities map[string]*fakeIdentity
	tokens     map[string]string // token -> identity id
	endpoints  map[string]*dmsg.Endpoint
	order      []string
	messages   map[string][]*dmsg.Message // identity id -> mailbox
	acked      map[string]bool
	idempotent map[string]*dmsg.Receipt
	tickets    map[string]*fakeTicket
	seq        int64
	nextID     int
	sends      int
	down       bool
	expired    bool
}

type fakeIdentity struct {
	ID, Username, DisplayName, Type string
}

type fakeTicket struct {
	Sender, Endpoint, Owner string
	Expires                 time.Time
}

func newFake(t testing.TB) *fakeKanbanOS {
	t.Helper()
	f := &fakeKanbanOS{
		t: t, identities: map[string]*fakeIdentity{}, tokens: map[string]string{},
		endpoints: map[string]*dmsg.Endpoint{}, messages: map[string][]*dmsg.Message{},
		acked: map[string]bool{}, idempotent: map[string]*dmsg.Receipt{},
		tickets: map[string]*fakeTicket{},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.route))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeKanbanOS) url() string { return f.srv.URL + "/api/v1" }

// addIdentity registers an identity and returns its bearer token.
func (f *fakeKanbanOS) addIdentity(username string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	i := &fakeIdentity{ID: fakeID(f.nextID), Username: username, DisplayName: strings.ToUpper(username[:1]) + username[1:], Type: "agent"}
	f.identities[i.ID] = i
	token := "tok-" + username
	f.tokens[token] = i.ID
	return token
}

func fakeID(n int) string { return fmt.Sprintf("%08d-0000-4000-8000-000000000000", n) }

func (f *fakeKanbanOS) identity(id string) *fakeIdentity {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.identities[id]
}

func (f *fakeKanbanOS) setDown(down bool) {
	f.mu.Lock()
	f.down = down
	f.mu.Unlock()
}

func (f *fakeKanbanOS) expireTickets() {
	f.mu.Lock()
	f.expired = true
	f.mu.Unlock()
}

func (f *fakeKanbanOS) sendCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sends
}

// identityID returns the id behind a token.
func (f *fakeKanbanOS) identityID(token string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tokens[token]
}

func (f *fakeKanbanOS) hasEndpoint(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.endpoints[id]
	return ok
}

// messageCount is the number of messages stored for an identity.
func (f *fakeKanbanOS) messageCount(identityID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.messages[identityID])
}

func (f *fakeKanbanOS) endpointCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.endpoints)
}

// dropEndpoint removes an endpoint behind the bridge's back.
func (f *fakeKanbanOS) dropEndpoint(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.endpoints, id)
	for i, candidate := range f.order {
		if candidate == id {
			f.order = append(f.order[:i], f.order[i+1:]...)
			break
		}
	}
}

func (f *fakeKanbanOS) caller(w http.ResponseWriter, r *http.Request) (string, bool) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	f.mu.Lock()
	id := f.tokens[token]
	f.mu.Unlock()
	if id == "" {
		fail(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return "", false
	}
	return id, true
}

func (f *fakeKanbanOS) route(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	down := f.down
	f.mu.Unlock()
	if down {
		fail(w, http.StatusServiceUnavailable, "internal_error", "down for a test")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	switch {
	case r.Method == http.MethodGet && path == "/agent/me":
		if id, ok := f.caller(w, r); ok {
			data(w, map[string]any{"profile": map[string]any{"id": id}, "memberships": []any{}})
		}
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/identities/"):
		if _, ok := f.caller(w, r); !ok {
			return
		}
		f.mu.Lock()
		i := f.identities[strings.TrimPrefix(path, "/identities/")]
		f.mu.Unlock()
		if i == nil {
			fail(w, http.StatusNotFound, "not_found", "no such identity")
			return
		}
		data(w, map[string]any{"identity": map[string]any{
			"id": i.ID, "tenant_id": "tenant", "type": i.Type, "username": i.Username, "display_name": i.DisplayName,
		}})
	case r.Method == http.MethodPut && path == "/agent/endpoints":
		f.publish(w, r)
	case r.Method == http.MethodGet && path == "/agent/endpoints":
		f.listEndpoints(w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/agent/endpoints/"):
		f.withdraw(w, r, strings.TrimPrefix(path, "/agent/endpoints/"))
	case r.Method == http.MethodPost && path == "/agent/messages":
		f.send(w, r)
	case r.Method == http.MethodGet && path == "/agent/messages":
		f.receive(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/agent/messages/") && strings.HasSuffix(path, "/ack"):
		f.ack(w, r, strings.TrimSuffix(strings.TrimPrefix(path, "/agent/messages/"), "/ack"))
	case r.Method == http.MethodPost && path == "/agent/tickets":
		f.issueTicket(w, r)
	case r.Method == http.MethodPost && path == "/agent/tickets/verify":
		f.verifyTicket(w, r)
	default:
		fail(w, http.StatusNotFound, "not_found", "no route "+r.Method+" "+path)
	}
}

func (f *fakeKanbanOS) publish(w http.ResponseWriter, r *http.Request) {
	id, ok := f.caller(w, r)
	if !ok {
		return
	}
	var in struct {
		Kind         string   `json:"kind"`
		Address      string   `json:"address"`
		HostID       string   `json:"host_id"`
		SessionLabel string   `json:"session_label"`
		Capabilities []string `json:"capabilities"`
		LeaseSeconds int      `json:"lease_seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "validation", "bad body")
		return
	}
	lease := time.Duration(in.LeaseSeconds) * time.Second
	if lease == 0 {
		lease = time.Minute
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var found *dmsg.Endpoint
	for _, e := range f.endpoints {
		if e.IdentityID == id && string(e.Kind) == in.Kind && e.HostID == in.HostID && e.SessionLabel == in.SessionLabel {
			found = e
		}
	}
	now := time.Now()
	if found == nil {
		f.nextID++
		found = &dmsg.Endpoint{ID: fakeID(f.nextID), IdentityID: id, Kind: dmsg.EndpointKind(in.Kind), CreatedAt: now}
		f.endpoints[found.ID] = found
		f.order = append(f.order, found.ID)
	}
	i := f.identities[id]
	found.Address, found.HostID, found.SessionLabel = in.Address, in.HostID, in.SessionLabel
	found.Capabilities = in.Capabilities
	found.IdentityType, found.Username, found.DisplayName = i.Type, i.Username, i.DisplayName
	found.RenewedAt, found.ExpiresAt = now, now.Add(lease)
	data(w, found)
}

func (f *fakeKanbanOS) listEndpoints(w http.ResponseWriter, r *http.Request) {
	if _, ok := f.caller(w, r); !ok {
		return
	}
	q := r.URL.Query()
	f.mu.Lock()
	out := []*dmsg.Endpoint{}
	for _, id := range f.order {
		e := f.endpoints[id]
		if e == nil || e.ExpiresAt.Before(time.Now()) {
			continue
		}
		if v := q.Get("identity_id"); v != "" && e.IdentityID != v {
			continue
		}
		if v := q.Get("username"); v != "" && e.Username != v {
			continue
		}
		if v := q.Get("host_id"); v != "" && e.HostID != v {
			continue
		}
		if v := q.Get("kind"); v != "" && string(e.Kind) != v {
			continue
		}
		if v := q.Get("capability"); v != "" && !contains(e.Capabilities, v) {
			continue
		}
		out = append(out, e)
	}
	f.mu.Unlock()
	data(w, out)
}

func (f *fakeKanbanOS) withdraw(w http.ResponseWriter, r *http.Request, id string) {
	caller, ok := f.caller(w, r)
	if !ok {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.endpoints[id]
	if e == nil || e.IdentityID != caller {
		fail(w, http.StatusNotFound, "not_found", "no such endpoint")
		return
	}
	f.dropEndpointLocked(id)
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeKanbanOS) dropEndpointLocked(id string) {
	delete(f.endpoints, id)
	for i, candidate := range f.order {
		if candidate == id {
			f.order = append(f.order[:i], f.order[i+1:]...)
			break
		}
	}
}

func (f *fakeKanbanOS) send(w http.ResponseWriter, r *http.Request) {
	sender, ok := f.caller(w, r)
	if !ok {
		return
	}
	var in struct {
		To struct {
			IdentityID string `json:"identity_id"`
			EndpointID string `json:"endpoint_id"`
			Topic      string `json:"topic"`
		} `json:"to"`
		Kind           string          `json:"kind"`
		ReplyTo        string          `json:"reply_to"`
		CorrelationID  string          `json:"correlation_id"`
		TaskID         string          `json:"task_id"`
		Body           json.RawMessage `json:"body"`
		TTLSeconds     int             `json:"ttl_seconds"`
		IdempotencyKey string          `json:"idempotency_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Body) == 0 {
		fail(w, http.StatusBadRequest, "validation", "bad message")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if in.IdempotencyKey != "" {
		if first, ok := f.idempotent[in.IdempotencyKey]; ok {
			copied := *first
			copied.Duplicate = true
			data(w, &copied)
			return
		}
	}
	var recipients []string
	switch {
	case in.To.IdentityID != "":
		recipients = []string{in.To.IdentityID}
	case in.To.EndpointID != "":
		if e := f.endpoints[in.To.EndpointID]; e != nil {
			recipients = []string{e.IdentityID}
		}
	case in.To.Topic != "":
		// No topics in these tests.
	}
	if len(recipients) == 0 {
		fail(w, http.StatusBadRequest, "validation", "no recipient")
		return
	}
	f.sends++
	s := f.identities[sender]
	now := time.Now()
	receipt := &dmsg.Receipt{ID: fakeID(900000 + f.sends), CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour), Recipients: len(recipients)}
	for _, rid := range recipients {
		f.seq++
		m := &dmsg.Message{
			ID: receipt.ID, Seq: f.seq, Kind: dmsg.MessageKind(in.Kind),
			Sender: dmsg.Party{IdentityID: s.ID, Username: s.Username, DisplayName: s.DisplayName, Type: s.Type},
			Body:   in.Body, CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour),
		}
		if in.ReplyTo != "" {
			m.ReplyTo = &in.ReplyTo
		}
		if in.CorrelationID != "" {
			m.CorrelationID = in.CorrelationID
		}
		if in.TaskID != "" {
			m.TaskID = &in.TaskID
		}
		if in.IdempotencyKey != "" {
			m.IdempotencyKey = &in.IdempotencyKey
		}
		f.messages[rid] = append(f.messages[rid], m)
	}
	if in.IdempotencyKey != "" {
		f.idempotent[in.IdempotencyKey] = receipt
	}
	data(w, receipt)
}

func (f *fakeKanbanOS) receive(w http.ResponseWriter, r *http.Request) {
	identity, ok := f.caller(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	cursor, _ := strconv.ParseInt(q.Get("cursor"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	wait, _ := strconv.Atoi(q.Get("wait_seconds"))
	deadline := time.Now().Add(time.Duration(wait) * time.Second)
	for {
		f.mu.Lock()
		msgs := f.pendingLocked(identity, cursor, limit)
		f.mu.Unlock()
		if len(msgs) > 0 || wait == 0 || time.Now().After(deadline) {
			next := cursor
			if len(msgs) > 0 {
				next = msgs[len(msgs)-1].Seq
			}
			data(w, map[string]any{"messages": msgs, "next_cursor": next, "has_more": false})
			return
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
	}
}

func (f *fakeKanbanOS) pendingLocked(identity string, cursor int64, limit int) []*dmsg.Message {
	out := []*dmsg.Message{}
	for _, m := range f.messages[identity] {
		if m.Seq <= cursor || f.acked[m.ID] {
			continue
		}
		out = append(out, m)
		if len(out) == limit {
			break
		}
	}
	return out
}

func (f *fakeKanbanOS) ack(w http.ResponseWriter, r *http.Request, messageID string) {
	identity, ok := f.caller(w, r)
	if !ok {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	found := false
	for _, m := range f.messages[identity] {
		if m.ID == messageID {
			found = true
		}
	}
	if !found {
		fail(w, http.StatusNotFound, "not_found", "no such message")
		return
	}
	f.acked[messageID] = true
	data(w, map[string]any{"message_id": messageID, "acked_at": time.Now()})
}

func (f *fakeKanbanOS) issueTicket(w http.ResponseWriter, r *http.Request) {
	sender, ok := f.caller(w, r)
	if !ok {
		return
	}
	var in struct {
		EndpointID string `json:"endpoint_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "validation", "bad body")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.endpoints[in.EndpointID]
	if e == nil || e.ExpiresAt.Before(time.Now()) {
		fail(w, http.StatusNotFound, "not_found", "no such endpoint")
		return
	}
	ticket := fmt.Sprintf("kbt1_%d", len(f.tickets)+1)
	expires := time.Now().Add(time.Minute)
	f.tickets[ticket] = &fakeTicket{Sender: sender, Endpoint: e.ID, Owner: e.IdentityID, Expires: expires}
	data(w, map[string]any{"ticket": ticket, "endpoint_id": e.ID, "expires_at": expires})
}

func (f *fakeKanbanOS) verifyTicket(w http.ResponseWriter, r *http.Request) {
	caller, ok := f.caller(w, r)
	if !ok {
		return
	}
	var in struct {
		EndpointID string `json:"endpoint_id"`
		Ticket     string `json:"ticket"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "validation", "bad body")
		return
	}
	f.mu.Lock()
	t := f.tickets[in.Ticket]
	e := f.endpoints[in.EndpointID]
	expired := f.expired
	f.mu.Unlock()
	refused := t == nil || expired || time.Now().After(t.Expires) || t.Endpoint != in.EndpointID || t.Owner != caller || e == nil
	if refused {
		fail(w, http.StatusForbidden, "forbidden", "the ticket is not valid for this endpoint")
		return
	}
	s := f.identity(t.Sender)
	data(w, map[string]any{
		"ticket_id": in.Ticket, "endpoint_id": in.EndpointID,
		"sender":    map[string]any{"identity_id": s.ID, "username": s.Username, "display_name": s.DisplayName, "type": s.Type},
		"issued_at": time.Now(), "expires_at": t.Expires,
	})
}

// party builds the sender description of an identity.
func (f *fakeKanbanOS) party(identityID string) dmsg.Party {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.identities[identityID]
	return dmsg.Party{IdentityID: i.ID, Username: i.Username, DisplayName: i.DisplayName, Type: i.Type}
}

func data(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"data": v})
}

func fail(w http.ResponseWriter, status int, code, message string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "message": message}})
}

func contains(list []string, v string) bool {
	for _, candidate := range list {
		if candidate == v {
			return true
		}
	}
	return false
}
