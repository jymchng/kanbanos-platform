package agent_test

import (
	"context"
	"testing"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// ---- fakes: only the methods these tests drive are overridden ----

type fakeAgentRepo struct {
	appagent.Repository // embedded nil interface satisfies the rest
	profiles            map[string]*dagent.Profile
	delegations         []*dagent.Delegation
	handoffs            []dagent.Handoff
}

func (f *fakeAgentRepo) GetProfile(_ context.Context, _, agentID string) (*dagent.Profile, error) {
	p, ok := f.profiles[agentID]
	if !ok {
		return nil, apperrors.NotFound("agent %q not found", agentID)
	}
	return p, nil
}

func (f *fakeAgentRepo) CreateDelegation(_ context.Context, d *dagent.Delegation) error {
	f.delegations = append(f.delegations, d)
	return nil
}

func (f *fakeAgentRepo) CreateHandoff(_ context.Context, h *dagent.Handoff) error {
	f.handoffs = append(f.handoffs, *h)
	return nil
}

func (f *fakeAgentRepo) ListHandoffs(_ context.Context, _, taskID string) ([]dagent.Handoff, error) {
	out := []dagent.Handoff{}
	for _, h := range f.handoffs {
		if h.TaskID == taskID {
			out = append(out, h)
		}
	}
	return out, nil
}

type fakeTaskClaimer struct{ task *dtask.Task }

func (f *fakeTaskClaimer) Get(context.Context, string, string) (*dtask.Task, error) {
	if f.task == nil {
		return nil, apperrors.NotFound("task not found")
	}
	return f.task, nil
}
func (f *fakeTaskClaimer) ClaimForAgent(context.Context, string, string, string, int) (*dtask.Task, error) {
	return f.task, nil
}
func (f *fakeTaskClaimer) ReleaseForAgent(context.Context, string, string, string, int) (*dtask.Task, error) {
	return f.task, nil
}
func (f *fakeTaskClaimer) CompleteTask(context.Context, string, string, apptask.CompleteInput) (*dtask.Task, error) {
	return f.task, nil
}
func (f *fakeTaskClaimer) List(context.Context, string, dtask.Filter, pagination.PageRequest) (pagination.Page[dtask.Task], error) {
	return pagination.Page[dtask.Task]{}, nil
}

type noCapTaskTypes struct{}

func (noCapTaskTypes) Get(context.Context, string, string) (*dtask.TaskType, error) {
	return &dtask.TaskType{Key: "task", Name: "Task", WorkflowKey: "software_dev", Active: true}, nil
}

type fakeIdentities struct{ appagent.IdentityWriter }

type allowAgentEnforcer struct{}

func (allowAgentEnforcer) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: true, Reason: "test allow-all"}
}

type recordEvents struct{ published []devent.Event }

func (f *recordEvents) Publish(_ context.Context, evt devent.Event) error {
	f.published = append(f.published, evt)
	return nil
}

type passthroughAgentTx struct{}

func (passthroughAgentTx) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return fn(ctx)
}

func newAgentFixture() (*appagent.Service, *fakeAgentRepo, *recordEvents) {
	repo := &fakeAgentRepo{profiles: map[string]*dagent.Profile{
		"agent-b": {ID: "agent-b", TenantID: "t1", Status: dagent.StatusAvailable},
	}}
	events := &recordEvents{}
	tasks := &fakeTaskClaimer{task: &dtask.Task{
		ID: "task-1", TenantID: "t1", TypeKey: "task", StateKey: "implementation",
	}}
	svc := appagent.NewService(repo, tasks, noCapTaskTypes{}, fakeIdentities{}, allowAgentEnforcer{}, events, passthroughAgentTx{})
	return svc, repo, events
}

func TestDelegateCreatesStructuredHandoff(t *testing.T) {
	svc, repo, events := newAgentFixture()

	if _, err := svc.Delegate(context.Background(), "t1", appagent.DelegationInput{
		TaskID: "task-1", CoordinatorID: "agent-a", DelegateAgentID: "agent-b",
		Note:          "take over the migration",
		ToRole:        "reviewer",
		Decisions:     []string{"single table for reviews and verdicts"},
		ArtifactLinks: []string{"https://github.com/jymchng/kanbanos-platform/pull/1"},
		OpenQuestions: []string{"partial index for the queue?"},
	}); err != nil {
		t.Fatalf("delegate: %v", err)
	}
	if len(repo.delegations) != 1 {
		t.Fatalf("expected one delegation, got %d", len(repo.delegations))
	}
	if len(repo.handoffs) != 1 {
		t.Fatalf("expected one handoff, got %d", len(repo.handoffs))
	}
	h := repo.handoffs[0]
	if h.Source != dagent.HandoffSourceDelegation {
		t.Errorf("source = %q, want delegation", h.Source)
	}
	if h.FromIdentityID != "agent-a" || h.ToIdentityID != "agent-b" {
		t.Errorf("identities = %s -> %s, want agent-a -> agent-b", h.FromIdentityID, h.ToIdentityID)
	}
	if h.FromRole != "coordinator" || h.ToRole != "reviewer" {
		t.Errorf("roles = %q -> %q, want coordinator -> reviewer", h.FromRole, h.ToRole)
	}
	if h.Summary != "take over the migration" {
		t.Errorf("summary = %q, want the delegation note", h.Summary)
	}
	if h.TaskState != "implementation" {
		t.Errorf("task_state = %q, want the resulting task state", h.TaskState)
	}
	if len(h.Decisions) != 1 || len(h.ArtifactLinks) != 1 || len(h.OpenQuestions) != 1 {
		t.Errorf("structured fields not stored: %+v", h)
	}
	found := false
	for _, e := range events.published {
		if e.Type == devent.TypeHandoffCreated {
			found = true
		}
	}
	if !found {
		t.Errorf("expected a %s event", devent.TypeHandoffCreated)
	}
}

func TestCreateHandoffManual(t *testing.T) {
	svc, repo, _ := newAgentFixture()
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: "u1", TenantID: "t1", Type: appctx.ActorHuman})

	h, err := svc.CreateHandoff(ctx, "t1", "task-1", appagent.HandoffInput{
		Summary:       "  implementation done  ",
		ToRole:        "reviewer",
		Decisions:     []string{" d1 ", ""},
		ArtifactLinks: []string{"pr-1"},
	})
	if err != nil {
		t.Fatalf("create handoff: %v", err)
	}
	if h.Summary != "implementation done" {
		t.Errorf("summary not trimmed: %q", h.Summary)
	}
	if h.Source != dagent.HandoffSourceManual {
		t.Errorf("source = %q, want manual", h.Source)
	}
	if h.FromIdentityID != "u1" || h.CreatedBy != "u1" {
		t.Errorf("from identity should default to the caller: %+v", h)
	}
	if h.TaskState != "implementation" {
		t.Errorf("task_state = %q, want implementation", h.TaskState)
	}
	if len(h.Decisions) != 1 || h.Decisions[0] != "d1" {
		t.Errorf("decisions not compacted: %v", h.Decisions)
	}
	list, err := svc.ListHandoffs(ctx, "t1", "task-1")
	if err != nil || len(list) != 1 {
		t.Fatalf("list handoffs: %v (n=%d)", err, len(list))
	}
	if len(repo.handoffs) != 1 {
		t.Fatalf("handoff not persisted")
	}
}

func TestCreateHandoffRequiresSummary(t *testing.T) {
	svc, _, _ := newAgentFixture()
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: "u1", TenantID: "t1", Type: appctx.ActorHuman})
	_, err := svc.CreateHandoff(ctx, "t1", "task-1", appagent.HandoffInput{ToRole: "reviewer"})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation error, got %v", err)
	}
}

func (allowAgentEnforcer) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}
