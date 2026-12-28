package websocket

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
)

func (s *memorySource) EventPlaces(_ context.Context, tenantID string, seqs []int64) (map[int64]dpolicy.EventPlace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.placeReads++
	out := map[int64]dpolicy.EventPlace{}
	for _, seq := range seqs {
		if evt := s.events[seq]; evt.TenantID == tenantID {
			board, found := s.boards[evt.AggregateID]
			from, moved := s.movedFrom[seq]
			out[seq] = dpolicy.EventPlace{Type: evt.AggregateType, Found: found, WorkspaceID: "w", BoardID: board, Moved: moved, From: from}
		}
	}
	return out, nil
}

// ReadableNotifications takes the title of a notification for its board.
func (s *memorySource) ReadableNotifications(_ context.Context, _ string, scope dpolicy.ReadScope, ids []string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, n := range s.notifications {
		if slices.Contains(ids, n.ID) && scope.Board("w", n.Title) {
			out = append(out, n.ID)
		}
	}
	return out, nil
}

// limits is a Limiter: only tenants named "limited…" limit reading, and an
// identity reads the boards it has.
type limits struct {
	mu     sync.Mutex
	boards map[string][]string
	loads  int
	err    error
}

func (l *limits) LimitsReading(_ context.Context, tenantID string) (bool, error) {
	return strings.HasPrefix(tenantID, "limited"), nil
}

func (l *limits) ReadScope(ctx context.Context, _ string) (dpolicy.ReadScope, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.loads++
	idn, _ := appctx.IdentityFrom(ctx)
	return dpolicy.ReadScope{Boards: l.boards[idn.ID]}, l.err
}

func (l *limits) set(identity string, boards ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.boards[identity] = boards
}

func (l *limits) loaded() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.loads
}

// onBoard puts cards on a board.
func (f *fixture) onBoard(board string, cards ...string) {
	f.src.mu.Lock()
	defer f.src.mu.Unlock()
	if f.src.boards == nil {
		f.src.boards, f.src.movedFrom = map[string]string{}, map[int64]string{}
	}
	for _, card := range cards {
		f.src.boards[card] = board
	}
}

func (c *testClient) wantNothing() {
	c.t.Helper()
	// Everything handed over so far is delivered before a later batch, so a
	// pong alone would not prove it; wait a moment as well.
	time.Sleep(50 * time.Millisecond)
	c.ping()
}

func TestLimitedConnectionsGetWhatTheirOwnerMayRead(t *testing.T) {
	f := newFixture(t)
	f.onBoard("a", "card-a")
	f.onBoard("b", "card-b")
	f.limits.set("ann", "a")
	f.limits.set("bob", "b")
	ann, bob := f.dial("limited", "ann"), f.dial("limited", "bob")
	ann.subscribe([]string{"all"})
	bob.subscribe([]string{"all"})

	f.publish(taskEvent(1, "limited", "card-a"), taskEvent(2, "limited", "card-b"),
		taskEvent(3, "limited", "gone"), taskEvent(4, "limited", "card-a"))
	ann.wantSeqs(1, 4)
	bob.wantSeqs(2)
	bob.wantNothing()
	f.src.mu.Lock()
	if f.src.placeReads != 1 {
		t.Errorf("one batch looked up places %d times, want once for all connections", f.src.placeReads)
	}
	f.src.mu.Unlock()

	// The same rule applies to a replay.
	again := f.dial("limited", "ann")
	again.subscribe([]string{"all"})
	again.requestReplay(0)
	again.wantSeqs(1, 4)
	again.wantNothing()

	// And to notifications, whose text would show the card.
	f.src.mu.Lock()
	for i, board := range []string{"b", "a"} {
		f.src.notifications = append(f.src.notifications, dnotification.Notification{
			ID: fmt.Sprint("n", i), TenantID: "limited", RecipientID: "ann", Title: board, CreatedAt: time.Now()})
	}
	f.src.mu.Unlock()
	wake(f.inboxWake)
	if got := ann.next("notification").Payload; got.Title != "a" {
		t.Errorf("got a notification about board %q", got.Title)
	}
	ann.wantNothing()
}

func TestCardThatMovesOutOfSightIsRemoved(t *testing.T) {
	f := newFixture(t)
	f.onBoard("b", "card")
	f.src.movedFrom[1] = "a"
	f.limits.set("ann", "a")
	f.limits.set("bob", "b")
	f.limits.set("eve", "c")
	ann, bob, eve := f.dial("limited", "ann"), f.dial("limited", "bob"), f.dial("limited", "eve")
	for _, c := range []*testClient{ann, bob, eve} {
		c.subscribe([]string{"board"})
	}
	move := taskEvent(1, "limited", "card")
	move.ActorID = "mover"
	f.publish(move, taskEvent(2, "limited", "card"))

	got := ann.next("event")
	if !got.Removed || got.Seq != 1 || got.Event["aggregate_id"] != "card" || got.Event["type"] != "task.updated" {
		t.Errorf("the reader of the old board got %+v", got)
	}
	for key := range got.Event {
		if !slices.Contains([]string{"tenant_id", "workspace_id", "type", "aggregate_type", "aggregate_id", "occurred_at"}, key) {
			t.Errorf("the removal says %s = %v", key, got.Event[key])
		}
	}
	ann.wantNothing() // the card's life goes on unseen
	if got := bob.next("event"); got.Removed || got.Event["actor_id"] != "mover" {
		t.Errorf("the reader of the new board got %+v", got)
	}
	bob.wantSeqs(2)
	eve.wantNothing()
}

func TestScopeIsLoadedAgain(t *testing.T) {
	f := newFixture(t)
	f.onBoard("a", "card")
	c := f.dial("limited", "ann")
	c.subscribe([]string{"all"})
	f.publish(taskEvent(1, "limited", "card"))
	c.wantNothing()

	// A change nobody announced waits for scopeAge, one that is announced does not.
	f.limits.set("ann", "a")
	f.publish(taskEvent(2, "limited", "card"))
	c.wantNothing()
	if n := f.limits.loaded(); n != 1 {
		t.Errorf("the scope was loaded %d times, want once", n)
	}
	f.hub.ReloadScopes()
	f.publish(taskEvent(3, "limited", "card"))
	c.wantSeqs(3)

	// A moved node changes scopes; the event itself announces it.
	f.limits.set("ann")
	move := devent.Event{ID: "move", Seq: 4, TenantID: "limited", Type: devent.TypeNodeMoved, AggregateType: "hierarchy_node", AggregateID: "node"}
	f.publish(move, taskEvent(5, "limited", "card"))
	c.wantNothing()
}

func TestScopeIsLoadedAgainAfterItsAge(t *testing.T) {
	if maxScopeAge > time.Minute {
		t.Errorf("a connection keeps its scope for %v, the documented bound is a minute", maxScopeAge)
	}
	f := newFixture(t, func(h *Hub) { h.scopeAge = time.Millisecond })
	f.onBoard("a", "card")
	f.limits.set("ann", "a")
	c := f.dial("limited", "ann")
	c.subscribe([]string{"all"})
	f.publish(taskEvent(1, "limited", "card"))
	c.wantSeqs(1)
	f.limits.set("ann")
	time.Sleep(5 * time.Millisecond)
	f.publish(taskEvent(2, "limited", "card"))
	c.wantNothing()
}

// An unanswered question about who may read must not show anything, and must
// not leave a silent gap either.
func TestUnknownScopeEndsTheConnection(t *testing.T) {
	f := newFixture(t)
	f.onBoard("a", "card")
	f.limits.err = errors.New("database is down")
	c, other := f.dial("limited", "ann"), f.dial("open", "bob")
	c.subscribe([]string{"all"})
	other.subscribe([]string{"all"})
	f.publish(taskEvent(1, "limited", "card"), taskEvent(2, "open", "card"))
	other.wantSeqs(2)
	c.wantClose(websocket.CloseInternalServerErr)
}

// A tenant without the setting costs no question to the database.
func TestUnlimitedTenantAsksNothing(t *testing.T) {
	f := newFixture(t)
	c := f.dial("open", "ann")
	c.subscribe([]string{"all"})
	f.publish(taskEvent(1, "open", "card"))
	c.wantSeqs(1)
	c.requestReplay(0)
	f.notify("n1", "open", "ann", "text")
	c.next("notification")
	c.wantNothing()
	f.src.mu.Lock()
	defer f.src.mu.Unlock()
	if f.src.placeReads != 0 || f.limits.loaded() != 0 {
		t.Errorf("places read %d times, scopes loaded %d times", f.src.placeReads, f.limits.loaded())
	}
}

func BenchmarkPumpEvents(b *testing.B) {
	const clients, batch = 100, 100
	for _, bench := range []struct {
		name    string
		limiter Limiter
	}{{"without limiter", nil}, {"setting off", &limits{}}} {
		b.Run(bench.name, func(b *testing.B) {
			src := &memorySource{events: map[int64]devent.Event{}}
			for seq := int64(1); seq <= batch; seq++ {
				src.events[seq] = devent.Event{ID: "e", Seq: seq, TenantID: "open", Type: "task.updated", AggregateType: "task", AggregateID: "x"}
			}
			h := NewHub(nil, "", nil, src, bench.limiter)
			all := make([]*client, clients)
			for i := range all {
				all[i] = newClient(nil, session{tenantID: "open", identityID: fmt.Sprint(i)}, func() {})
				all[i].subscribe([]string{"all"}, nil)
				h.register(all[i])
			}
			b.ResetTimer()
			for b.Loop() {
				for _, c := range all {
					c.delivered = seqWindow{}
				}
				if err := h.pumpEvents(b.Context(), &tail{}); err != nil {
					b.Fatal(err)
				}
				for _, c := range all {
					for len(c.send) > 0 {
						<-c.send
					}
				}
			}
		})
	}
}
