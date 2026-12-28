package agent_test

import (
	"context"
	"testing"
	"time"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// fakePresenceRepo embeds the full repository interface and implements only
// the presence surface used by these tests.
type fakePresenceRepo struct {
	appagent.Repository
	profile  *dagent.Profile
	presence *dagent.Presence
	events   []dagent.PresenceEvent
	boards   map[string][]string

	listSince time.Time
	listPage  pagination.PageRequest
}

func (f *fakePresenceRepo) GetProfile(_ context.Context, _, agentID string) (*dagent.Profile, error) {
	if f.profile == nil || f.profile.ID != agentID {
		return nil, apperrors.NotFound("agent profile not found")
	}
	return f.profile, nil
}

func (f *fakePresenceRepo) UpsertPresence(_ context.Context, p *dagent.Presence) error {
	f.presence = p
	return nil
}

func (f *fakePresenceRepo) BoardIDsForTasks(_ context.Context, _ string, taskIDs []string) ([]string, error) {
	out := []string{}
	for _, id := range taskIDs {
		out = append(out, f.boards[id]...)
	}
	return out, nil
}

func (f *fakePresenceRepo) InsertPresenceEvent(_ context.Context, e *dagent.PresenceEvent) error {
	f.events = append(f.events, *e)
	return nil
}

func (f *fakePresenceRepo) ListPresence(_ context.Context, _ string, activeSince time.Time, _ *dagent.Status, _ dpolicy.ReadScope, page pagination.PageRequest) ([]dagent.Presence, int64, error) {
	f.listSince = activeSince
	f.listPage = page
	if f.presence == nil {
		return []dagent.Presence{}, 0, nil
	}
	return []dagent.Presence{*f.presence}, 1, nil
}

type fakeEvents struct{ published []devent.Event }

func (f *fakeEvents) Publish(_ context.Context, evt devent.Event) error {
	f.published = append(f.published, evt)
	return nil
}

func agentCtx(agentID string) context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: agentID, TenantID: "t1", Type: appctx.ActorAgent,
	})
}

func newPresenceFixture() (*appagent.Service, *fakePresenceRepo, *fakeEvents) {
	repo := &fakePresenceRepo{
		profile:  &dagent.Profile{ID: "a1", TenantID: "t1", Status: dagent.StatusBusy, ActiveTasks: 2},
		presence: &dagent.Presence{AgentID: "a1", TenantID: "t1", Status: dagent.StatusBusy, ActiveTaskCount: 2},
		boards:   map[string][]string{"task-1": {"b1"}},
	}
	events := &fakeEvents{}
	return appagent.NewService(repo, nil, nil, nil, policytest.AllowAll{}, events, passthroughAgentTx{}), repo, events
}

func TestHeartbeatRecordsPresenceEventAndDomainEvent(t *testing.T) {
	svc, repo, events := newPresenceFixture()
	count := 3
	p, err := svc.Heartbeat(agentCtx("a1"), "t1", appagent.HeartbeatInput{
		ActiveTaskCount: &count,
		TaskIDs:         []string{"task-1"},
	})
	if err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	if p.AgentID != "a1" || p.Status != dagent.StatusBusy || p.ActiveTaskCount != 3 {
		t.Fatalf("unexpected presence: %+v", p)
	}
	if repo.presence == nil || repo.presence.LastSeenAt.IsZero() {
		t.Fatalf("presence row not upserted: %+v", repo.presence)
	}
	if len(repo.events) != 1 {
		t.Fatalf("expected one presence event, got %d", len(repo.events))
	}
	if len(repo.events[0].BoardIDs) != 1 || repo.events[0].BoardIDs[0] != "b1" {
		t.Fatalf("presence event board scope = %v, want [b1]", repo.events[0].BoardIDs)
	}
	if len(events.published) != 1 || events.published[0].Type != devent.TypeAgentPresence {
		t.Fatalf("expected agent.presence event, got %+v", events.published)
	}
}

func TestHeartbeatDefaultsToProfileCounters(t *testing.T) {
	svc, _, _ := newPresenceFixture()
	p, err := svc.Heartbeat(agentCtx("a1"), "t1", appagent.HeartbeatInput{})
	if err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	if p.Status != dagent.StatusBusy || p.ActiveTaskCount != 2 {
		t.Fatalf("defaults should come from the profile, got %+v", p)
	}
	if p.TaskIDs == nil {
		t.Fatalf("task_ids must be normalized to an empty slice")
	}
}

func TestHeartbeatRejectsInvalidStatus(t *testing.T) {
	svc, _, _ := newPresenceFixture()
	bad := dagent.Status("napping")
	_, err := svc.Heartbeat(agentCtx("a1"), "t1", appagent.HeartbeatInput{Status: &bad})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation error, got %v", err)
	}
}

func TestHeartbeatRequiresIdentity(t *testing.T) {
	svc, _, _ := newPresenceFixture()
	_, err := svc.Heartbeat(context.Background(), "t1", appagent.HeartbeatInput{})
	if !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Fatalf("expected unauthorized, got %v", err)
	}
}

func TestListActivePresenceWindowAndPagination(t *testing.T) {
	svc, repo, _ := newPresenceFixture()
	page, err := svc.ListActivePresence(agentCtx("a1"), "t1", time.Minute, nil, pagination.PageRequest{Limit: 10})
	if err != nil {
		t.Fatalf("ListActivePresence: %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("unexpected page: %+v", page)
	}
	if repo.listPage.Limit != 10 {
		t.Errorf("page request not forwarded: %+v", repo.listPage)
	}
	if age := time.Since(repo.listSince); age < 50*time.Second || age > 70*time.Second {
		t.Errorf("active-since should be about one minute ago, got %v", age)
	}
}
