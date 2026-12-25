package hierarchy_test

import (
	"context"
	"errors"
	"testing"

	apphierarchy "github.com/kanbanos/platform/internal/application/hierarchy"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	devent "github.com/kanbanos/platform/internal/domain/event"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
)

// recordedEvents keeps what a service publishes, or refuses it with err.
type recordedEvents struct {
	events []devent.Event
	err    error
}

func (r *recordedEvents) Publish(_ context.Context, evt devent.Event) error {
	if r.err == nil {
		r.events = append(r.events, evt)
	}
	return r.err
}

func TestMoveNodePublishesOldAndNewParent(t *testing.T) {
	first := 0
	for _, tc := range []struct {
		name, node string
		in         apphierarchy.MoveInput
		legacy     bool   // the old parent is in another workspace
		want       string // "" for no event
	}{
		{name: "to another parent", node: "b1", in: apphierarchy.MoveInput{NewParentID: ptr("p2")}, want: `{"new_parent_id":"p2","old_parent_id":"p1"}`},
		{name: "to the top", node: "f2", want: `{"new_parent_id":null,"old_parent_id":"p2"}`},
		{name: "new place under the same parent", node: "b1", in: apphierarchy.MoveInput{NewParentID: ptr("p1"), Position: &first}, want: `{"new_parent_id":"p1","old_parent_id":"p1"}`},
		{name: "nothing to do", node: "b1", in: apphierarchy.MoveInput{NewParentID: ptr("p1")}},
		{name: "refused", node: "p1", in: apphierarchy.MoveInput{NewParentID: ptr("b1")}},
		{name: "out of another workspace", node: "b1", in: apphierarchy.MoveInput{NewParentID: ptr("p2")}, legacy: true, want: `{"new_parent_id":"p2"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := newHierarchyFixture()
			if tc.legacy {
				repo.nodes["p1"].WorkspaceID = "w2"
			}
			published := &recordedEvents{}
			ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: "mover", TenantID: "t1", Type: appctx.ActorSystem})
			_, err := apphierarchy.NewService(repo, policytest.New(nil), published).MoveNode(ctx, "t1", tc.node, tc.in)
			if tc.want == "" {
				if len(published.events) != 0 {
					t.Errorf("published %+v", published.events)
				}
				return
			}
			if err != nil || len(published.events) != 1 {
				t.Fatalf("err = %v, events = %+v, want one event", err, published.events)
			}
			evt := published.events[0]
			if evt.Type != devent.TypeNodeMoved || evt.AggregateType != "hierarchy_node" || evt.AggregateID != tc.node ||
				evt.TenantID != "t1" || evt.WorkspaceID == nil || *evt.WorkspaceID != "w1" || evt.ActorID != "mover" {
				t.Errorf("event = %+v", evt)
			}
			if string(evt.Payload) != tc.want {
				t.Errorf("payload = %s, want %s", evt.Payload, tc.want)
			}
		})
	}
}

func TestMoveNodeFailsWhenItsEventIsNotStored(t *testing.T) {
	repo, _ := newHierarchyFixture()
	refused := errors.New("outbox unavailable")
	_, err := apphierarchy.NewService(repo, policytest.New(nil), &recordedEvents{err: refused}).
		MoveNode(context.Background(), "t1", "b1", apphierarchy.MoveInput{NewParentID: ptr("p2")})
	if !errors.Is(err, refused) {
		t.Errorf("err = %v, want the publisher's error, which rolls the move back", err)
	}
}
