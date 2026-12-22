package agentevents

import (
	"context"
	"log/slog"
	"testing"
	"time"

	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

type fakeEnforcer struct {
	allowed bool
	reason  string
	calls   []string
}

func (f *fakeEnforcer) Authorize(_ context.Context, action, resourceType string, res dpolicy.Resource) dpolicy.Decision {
	f.calls = append(f.calls, action+"@"+resourceType+"@"+res.TenantID)
	if f.allowed {
		return dpolicy.Decision{Allowed: true, Reason: "test allow"}
	}
	return dpolicy.Decision{Allowed: false, Reason: f.reason}
}

type fakeRepo struct {
	subs       map[string]devent.Subscription
	order      []string
	deliveries []devent.Delivery
	latest     int64
	pending    int64
	lag        int64

	listLimit    int
	ackedID      string
	ackedBy      string
	deletedID    string
	fanOutEvents []devent.Event
	fanOutCount  int
	fanOutErr    error
	pruneCalls   int
	targetsSet   int64
	pushTargets  int
}

func (f *fakeRepo) CountPushTargets(context.Context, string, string, string) (int, error) {
	return f.pushTargets, nil
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{subs: map[string]devent.Subscription{}}
}

func (f *fakeRepo) CreateSubscription(_ context.Context, sub *devent.Subscription) error {
	if sub.Delivery != nil {
		f.targetsSet++
		sub.Delivery.Generation = f.targetsSet
	}
	f.subs[sub.ID] = *sub
	f.order = append(f.order, sub.ID)
	return nil
}

func (f *fakeRepo) GetSubscription(_ context.Context, tenantID, subscriptionID string) (*devent.Subscription, error) {
	sub, ok := f.subs[subscriptionID]
	if !ok || sub.TenantID != tenantID {
		return nil, apperrors.NotFound("subscription not found")
	}
	out := sub
	if sub.Delivery != nil {
		target := *sub.Delivery
		out.Delivery = &target
	}
	return &out, nil
}

func (f *fakeRepo) ListSubscriptions(_ context.Context, tenantID, identityID string, page pagination.PageRequest) ([]devent.Subscription, int64, error) {
	var out []devent.Subscription
	for _, id := range f.order {
		sub := f.subs[id]
		if sub.TenantID == tenantID && sub.IdentityID == identityID {
			out = append(out, sub)
		}
	}
	total := int64(len(out))
	if page.Offset >= len(out) {
		return []devent.Subscription{}, total, nil
	}
	out = out[page.Offset:]
	if len(out) > page.Limit {
		out = out[:page.Limit]
	}
	return out, total, nil
}

func (f *fakeRepo) UpdateSubscription(_ context.Context, sub *devent.Subscription, change SubscriptionChange) error {
	if _, ok := f.subs[sub.ID]; !ok {
		return apperrors.NotFound("subscription not found")
	}
	if change.Delivery && sub.Delivery != nil {
		f.targetsSet++
		sub.Delivery.Generation = f.targetsSet
	}
	f.subs[sub.ID] = *sub
	return nil
}

func (f *fakeRepo) DeleteSubscription(_ context.Context, tenantID, subscriptionID, identityID string) error {
	sub, ok := f.subs[subscriptionID]
	if !ok || sub.TenantID != tenantID || sub.IdentityID != identityID {
		return apperrors.NotFound("subscription not found")
	}
	delete(f.subs, subscriptionID)
	f.deletedID = subscriptionID
	return nil
}

func (f *fakeRepo) LatestEventSeq(_ context.Context, _ string) (int64, error) {
	return f.latest, nil
}

func (f *fakeRepo) ListDeliveries(_ context.Context, _, subscriptionID string, cursor int64, limit int) ([]devent.Delivery, error) {
	f.listLimit = limit
	out := []devent.Delivery{}
	for _, d := range f.deliveries {
		if d.SubscriptionID == subscriptionID && d.EventSeq > cursor {
			out = append(out, d)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeRepo) AckDelivery(_ context.Context, _, identityID, deliveryID string) (*devent.Delivery, error) {
	f.ackedID = deliveryID
	f.ackedBy = identityID
	for i := range f.deliveries {
		if f.deliveries[i].ID == deliveryID {
			now := time.Now().UTC()
			f.deliveries[i].AckedAt = &now
			sub := f.subs[f.deliveries[i].SubscriptionID]
			if f.deliveries[i].EventSeq > sub.Cursor {
				sub.Cursor = f.deliveries[i].EventSeq
				f.subs[sub.ID] = sub
			}
			out := f.deliveries[i]
			return &out, nil
		}
	}
	return nil, apperrors.NotFound("delivery not found")
}

func (f *fakeRepo) SubscriptionStats(_ context.Context, _, _ string) (int64, int64, error) {
	return f.pending, f.lag, nil
}

func (f *fakeRepo) FanOut(_ context.Context, evt devent.Event) (int, error) {
	if f.fanOutErr != nil {
		return 0, f.fanOutErr
	}
	f.fanOutEvents = append(f.fanOutEvents, evt)
	return f.fanOutCount, nil
}

func (f *fakeRepo) PruneExpiredSubscriptions(_ context.Context) (int64, error) {
	f.pruneCalls++
	return 1, nil
}

func (f *fakeRepo) PruneDeliveries(_ context.Context, _ time.Duration, _ int) (int64, error) {
	f.pruneCalls++
	return 2, nil
}

func agentCtx(identityID string) context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: identityID, TenantID: "t1", Type: appctx.ActorAgent,
	})
}

func newTestService(repo *fakeRepo, allowed bool) *Service {
	svc := NewService(repo, &fakeEnforcer{allowed: allowed, reason: "policy says no"})
	fixed := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return fixed }
	return svc
}

func TestCreateStartsAtLatestSeqAndDefaultsExpiry(t *testing.T) {
	repo := newFakeRepo()
	repo.latest = 42
	svc := newTestService(repo, true)

	sub, err := svc.Create(agentCtx("i1"), "t1", CreateInput{
		Name: "  my stream  ", EventTypes: []string{"task.created", "task.created", "task.*"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if sub.IdentityID != "i1" || sub.TenantID != "t1" {
		t.Fatalf("subscription not identity/tenant scoped: %+v", sub)
	}
	if sub.Cursor != 42 {
		t.Fatalf("cursor = %d, want the latest tenant seq 42", sub.Cursor)
	}
	if sub.Name != "my stream" {
		t.Fatalf("name not trimmed: %q", sub.Name)
	}
	if len(sub.EventTypes) != 2 {
		t.Fatalf("duplicate event types not collapsed: %v", sub.EventTypes)
	}
	wantExpiry := svc.now().Add(DefaultExpiry)
	if sub.ExpiresAt == nil || !sub.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("default expiry = %v, want %v", sub.ExpiresAt, wantExpiry)
	}
	if sub.Status != devent.SubscriptionActive {
		t.Fatalf("status = %q, want active", sub.Status)
	}
}

func TestCreateValidation(t *testing.T) {
	repo := newFakeRepo()
	svc := newTestService(repo, true)
	past := svc.now().Add(-time.Hour)

	cases := []struct {
		name string
		in   CreateInput
	}{
		{"past expiry", CreateInput{ExpiresAt: &past}},
		{"bad status", CreateInput{Status: "sleeping"}},
		{"empty event type", CreateInput{EventTypes: []string{"task.created", " "}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.Create(agentCtx("i1"), "t1", tc.in); err == nil {
				t.Fatal("expected a validation error")
			} else if !apperrors.Is(err, apperrors.CodeValidation) {
				t.Fatalf("expected validation error, got %v", err)
			}
		})
	}

	far := svc.now().Add(MaxExpiry + time.Hour)
	if _, err := svc.Create(agentCtx("i1"), "t1", CreateInput{ExpiresAt: &far}); err == nil {
		t.Fatal("expected an expiry cap error")
	}
}

func TestCreateRequiresPermission(t *testing.T) {
	svc := newTestService(newFakeRepo(), false)
	_, err := svc.Create(agentCtx("i1"), "t1", CreateInput{})
	if err == nil || !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
}

func TestListOnlyOwnAndAttachesStats(t *testing.T) {
	repo := newFakeRepo()
	own := devent.Subscription{ID: "s1", TenantID: "t1", IdentityID: "i1", Status: devent.SubscriptionActive}
	foreign := devent.Subscription{ID: "s2", TenantID: "t1", IdentityID: "i2", Status: devent.SubscriptionActive}
	repo.subs["s1"], repo.subs["s2"] = own, foreign
	repo.order = []string{"s1", "s2"}
	repo.pending, repo.lag = 3, 7
	svc := newTestService(repo, true)

	page, err := svc.List(agentCtx("i1"), "t1", pagination.PageRequest{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != "s1" {
		t.Fatalf("list leaked another identity's subscription: %+v", page)
	}
	if page.Items[0].PendingDeliveries != 3 || page.Items[0].LagEvents != 7 {
		t.Fatalf("stats not attached: %+v", page.Items[0])
	}
}

func TestUpdateAppliesPatchAndClearsFilters(t *testing.T) {
	repo := newFakeRepo()
	board, task := "b1", "k1"
	repo.subs["s1"] = devent.Subscription{
		ID: "s1", TenantID: "t1", IdentityID: "i1", Name: "old",
		EventTypes: []string{"task.*"}, BoardID: &board, TaskID: &task,
		Status: devent.SubscriptionActive,
	}
	repo.order = []string{"s1"}
	svc := newTestService(repo, true)

	name := "new"
	types := []string{"task.created"}
	empty := ""
	status := "paused"
	updated, err := svc.Update(agentCtx("i1"), "t1", "s1", UpdateInput{
		Name: &name, EventTypes: &types, BoardID: &empty, TaskID: &empty,
		Status: &status, ClearExpiry: true,
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Name != "new" || len(updated.EventTypes) != 1 || updated.EventTypes[0] != "task.created" {
		t.Fatalf("patch not applied: %+v", updated)
	}
	if updated.BoardID != nil || updated.TaskID != nil {
		t.Fatalf("empty board/task ids should clear filters: %+v", updated)
	}
	if updated.Status != devent.SubscriptionPaused {
		t.Fatalf("status = %q, want paused", updated.Status)
	}
}

func TestForeignSubscriptionIsNotFound(t *testing.T) {
	repo := newFakeRepo()
	repo.subs["s1"] = devent.Subscription{ID: "s1", TenantID: "t1", IdentityID: "i2"}
	repo.order = []string{"s1"}
	svc := newTestService(repo, true)

	if _, err := svc.Get(agentCtx("i1"), "t1", "s1"); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Fatalf("Get should hide another identity's subscription, got %v", err)
	}
	if _, err := svc.Update(agentCtx("i1"), "t1", "s1", UpdateInput{}); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Fatalf("Update should hide another identity's subscription, got %v", err)
	}
	if err := svc.Delete(agentCtx("i1"), "t1", "s1"); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Fatalf("Delete should hide another identity's subscription, got %v", err)
	}
	if _, err := svc.Events(agentCtx("i1"), "t1", "s1", -1, 10); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Fatalf("Events should hide another identity's subscription, got %v", err)
	}
}

func TestEventsDefaultsToStoredCursorAndDetectsMore(t *testing.T) {
	repo := newFakeRepo()
	repo.subs["s1"] = devent.Subscription{ID: "s1", TenantID: "t1", IdentityID: "i1", Cursor: 10}
	repo.order = []string{"s1"}
	for seq := int64(11); seq <= 15; seq++ {
		repo.deliveries = append(repo.deliveries, devent.Delivery{ID: "d", SubscriptionID: "s1", TenantID: "t1", EventSeq: seq})
	}
	svc := newTestService(repo, true)

	page, err := svc.Events(agentCtx("i1"), "t1", "s1", -1, 3)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if repo.listLimit != 4 {
		t.Fatalf("repo limit = %d, want limit+1 to detect more", repo.listLimit)
	}
	if len(page.Events) != 3 || page.NextCursor != 13 || !page.HasMore {
		t.Fatalf("unexpected page: %+v", page)
	}
	if page.Events[0].EventSeq != 11 {
		t.Fatalf("default cursor should start after the stored cursor: %+v", page.Events[0])
	}

	// An explicit cursor replays from the beginning.
	page, err = svc.Events(agentCtx("i1"), "t1", "s1", 0, 2)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if page.Events[0].EventSeq != 11 || page.NextCursor != 12 {
		t.Fatalf("explicit cursor not honored: %+v", page)
	}
}

func TestAckUsesCallerIdentity(t *testing.T) {
	repo := newFakeRepo()
	repo.subs["s1"] = devent.Subscription{ID: "s1", TenantID: "t1", IdentityID: "i1"}
	repo.deliveries = []devent.Delivery{{ID: "d1", SubscriptionID: "s1", TenantID: "t1", EventSeq: 9}}
	svc := newTestService(repo, true)

	if _, err := svc.Ack(agentCtx("i1"), "t1", "d1"); err != nil {
		t.Fatalf("Ack: %v", err)
	}
	if repo.ackedID != "d1" || repo.ackedBy != "i1" {
		t.Fatalf("ack not identity scoped: id=%q by=%q", repo.ackedID, repo.ackedBy)
	}
	if repo.subs["s1"].Cursor != 9 {
		t.Fatalf("ack did not advance the cursor: %+v", repo.subs["s1"])
	}
}

func TestDeleteOwnSubscription(t *testing.T) {
	repo := newFakeRepo()
	repo.subs["s1"] = devent.Subscription{ID: "s1", TenantID: "t1", IdentityID: "i1"}
	repo.order = []string{"s1"}
	svc := newTestService(repo, true)
	if err := svc.Delete(agentCtx("i1"), "t1", "s1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if repo.deletedID != "s1" {
		t.Fatalf("repo delete not called: %q", repo.deletedID)
	}
}

func TestDispatcherFansOutAndPrunesAtMostOncePerMinute(t *testing.T) {
	repo := newFakeRepo()
	repo.fanOutCount = 2
	d := NewDispatcher(repo, slog.Default(), DispatcherOptions{Retention: time.Hour, MaxPerSubscription: 10})
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return now }

	evt := devent.Event{ID: "e1", TenantID: "t1", Type: "task.created", Seq: 5}
	if err := d.Emit(context.Background(), evt); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if len(repo.fanOutEvents) != 1 || repo.pruneCalls != 2 {
		t.Fatalf("fan-out=%d prune=%d", len(repo.fanOutEvents), repo.pruneCalls)
	}
	if err := d.Emit(context.Background(), evt); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if repo.pruneCalls != 2 {
		t.Fatalf("prune ran twice within a minute: %d", repo.pruneCalls)
	}
	now = now.Add(2 * time.Minute)
	if err := d.Emit(context.Background(), evt); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if repo.pruneCalls != 4 {
		t.Fatalf("prune did not run after the interval: %d", repo.pruneCalls)
	}
}

func TestDispatcherPropagatesFanOutError(t *testing.T) {
	repo := newFakeRepo()
	repo.fanOutErr = apperrors.Internal("boom")
	d := NewDispatcher(repo, slog.Default(), DispatcherOptions{})
	if err := d.Emit(context.Background(), devent.Event{ID: "e1"}); err == nil {
		t.Fatal("expected the fan-out error to propagate")
	}
}
