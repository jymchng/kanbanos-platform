package cycle

import (
	"context"
	"testing"
	"time"

	dboard "github.com/kanbanos/platform/internal/domain/board"
	dcycle "github.com/kanbanos/platform/internal/domain/cycle"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

type fakeRepo struct {
	cycles  map[string]*dcycle.Cycle
	byBoard []*dcycle.Cycle
	tasks   map[string][]dcycle.Task
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{cycles: map[string]*dcycle.Cycle{}, tasks: map[string][]dcycle.Task{}}
}

func (*fakeRepo) InTx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (r *fakeRepo) Create(_ context.Context, c *dcycle.Cycle) error {
	cp := *c
	r.cycles[c.ID] = &cp
	r.byBoard = append(r.byBoard, &cp)
	return nil
}

func (r *fakeRepo) Get(_ context.Context, _, cycleID string) (*dcycle.Cycle, error) {
	c, ok := r.cycles[cycleID]
	if !ok {
		return nil, apperrors.NotFound("cycle")
	}
	cp := *c
	return &cp, nil
}

func (r *fakeRepo) ListByBoard(context.Context, string, string) ([]dcycle.Cycle, error) {
	out := make([]dcycle.Cycle, 0, len(r.byBoard))
	for _, c := range r.byBoard {
		out = append(out, *c)
	}
	return out, nil
}

func (r *fakeRepo) Update(_ context.Context, c *dcycle.Cycle) error {
	cp := *c
	r.cycles[c.ID] = &cp
	for i, old := range r.byBoard {
		if old.ID == c.ID {
			r.byBoard[i] = &cp
		}
	}
	return nil
}

func (r *fakeRepo) Delete(_ context.Context, _, cycleID string) error {
	delete(r.cycles, cycleID)
	return nil
}

func (r *fakeRepo) AssignTask(_ context.Context, _, cycleID, taskID string) (bool, error) {
	r.tasks[cycleID] = append(r.tasks[cycleID], dcycle.Task{ID: taskID})
	return true, nil
}

func (r *fakeRepo) ClearTaskCycle(_ context.Context, _, cycleID, taskID string) (bool, error) {
	for i, task := range r.tasks[cycleID] {
		if task.ID == taskID {
			r.tasks[cycleID] = append(r.tasks[cycleID][:i], r.tasks[cycleID][i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

func (r *fakeRepo) ListTasks(_ context.Context, _, cycleID string, _ dpolicy.ReadScope) ([]dcycle.Task, error) {
	return append([]dcycle.Task(nil), r.tasks[cycleID]...), nil
}

func (r *fakeRepo) MoveTasks(_ context.Context, _, fromCycleID, toCycleID string, taskIDs []string) (int, error) {
	moved := 0
	for _, taskID := range taskIDs {
		var kept []dcycle.Task
		for _, task := range r.tasks[fromCycleID] {
			if task.ID == taskID {
				r.tasks[toCycleID] = append(r.tasks[toCycleID], task)
				moved++
				continue
			}
			kept = append(kept, task)
		}
		r.tasks[fromCycleID] = kept
	}
	return moved, nil
}

type fakeBoards struct{ board *dboard.BoardDefinition }

func (f fakeBoards) Get(context.Context, string, string) (*dboard.BoardDefinition, error) {
	return f.board, nil
}

type fakeWorkflows struct{ def *dworkflow.Definition }

func (f fakeWorkflows) GetPublished(context.Context, string, string) (*dworkflow.Definition, error) {
	return f.def, nil
}

type allowAll struct{}

func (allowAll) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: true}
}

func testContext() context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "user-1", TenantID: "tenant-1", Type: appctx.ActorHuman,
	})
}

func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 9, 0, 0, 0, time.UTC)
}

func newTestService(repo *fakeRepo) *Service {
	board := &dboard.BoardDefinition{
		ID: "board-1", TenantID: "tenant-1", WorkspaceID: "ws-1", WorkflowKey: "software_dev",
	}
	def := &dworkflow.Definition{
		Key: "software_dev",
		Document: dworkflow.DefinitionDocument{States: []dworkflow.State{
			{Key: "backlog", Category: dworkflow.CategoryOpen},
			{Key: "done", Category: dworkflow.CategoryDone},
			{Key: "cancelled", Category: dworkflow.CategoryCancelled},
		}},
	}
	return NewService(repo, fakeBoards{board}, fakeWorkflows{def}, allowAll{})
}

func TestCreateValidatesAndStoresCycle(t *testing.T) {
	repo := newFakeRepo()
	svc := newTestService(repo)
	start, end := day(2026, 1, 1), day(2026, 1, 15)

	c, err := svc.Create(testContext(), "board-1", CreateInput{Name: "Sprint 1", StartsAt: &start, EndsAt: &end})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if c.BoardID != "board-1" || c.TenantID != "tenant-1" || c.Name != "Sprint 1" {
		t.Errorf("unexpected cycle: %+v", c)
	}
	if _, ok := repo.cycles[c.ID]; !ok {
		t.Error("cycle was not persisted")
	}

	bad := end
	if _, err := svc.Create(testContext(), "board-1", CreateInput{Name: "Broken", StartsAt: &bad, EndsAt: &start}); err == nil {
		t.Error("ends_at before starts_at must be rejected")
	}
	if _, err := svc.Create(testContext(), "board-1", CreateInput{StartsAt: &start, EndsAt: &end}); err == nil {
		t.Error("a cycle without a name must be rejected")
	}
}

func TestRollForwardMovesOnlyOpenTasks(t *testing.T) {
	repo := newFakeRepo()
	svc := newTestService(repo)
	start, end := day(2026, 1, 1), day(2026, 1, 14)
	c1, err := svc.Create(testContext(), "board-1", CreateInput{Name: "Sprint 1", StartsAt: &start, EndsAt: &end})
	if err != nil {
		t.Fatal(err)
	}
	start2, end2 := day(2026, 1, 15), day(2026, 1, 28)
	c2, err := svc.Create(testContext(), "board-1", CreateInput{Name: "Sprint 2", StartsAt: &start2, EndsAt: &end2})
	if err != nil {
		t.Fatal(err)
	}
	repo.tasks[c1.ID] = []dcycle.Task{
		{ID: "t1", StateKey: "done", UpdatedAt: day(2026, 1, 5)},
		{ID: "t2", StateKey: "backlog", UpdatedAt: day(2026, 1, 5)},
		{ID: "t3", StateKey: "cancelled", UpdatedAt: day(2026, 1, 5)},
	}

	res, err := svc.RollForward(testContext(), c1.ID, "")
	if err != nil {
		t.Fatalf("roll forward: %v", err)
	}
	if res.Moved != 1 || res.ToCycleID != c2.ID {
		t.Fatalf("result = %+v, want one task moved to %s", res, c2.ID)
	}
	if got := repo.cycles[c1.ID].Status; got != dcycle.StatusCompleted {
		t.Errorf("source status = %q, want completed", got)
	}
	if len(repo.tasks[c2.ID]) != 1 || repo.tasks[c2.ID][0].ID != "t2" {
		t.Errorf("target tasks = %+v, want only the open t2", repo.tasks[c2.ID])
	}

	// A cycle with no later cycle cannot roll forward.
	repo.cycles["last"] = &dcycle.Cycle{ID: "last", TenantID: "tenant-1", BoardID: "board-1",
		StartsAt: start2, EndsAt: end2}
	if _, err := svc.RollForward(testContext(), "last", ""); err == nil {
		t.Error("roll forward without a later cycle must fail")
	}
}

func TestBurndownAndVelocity(t *testing.T) {
	repo := newFakeRepo()
	svc := newTestService(repo)
	start, end := day(2026, 1, 1), day(2026, 1, 10)
	c, err := svc.Create(testContext(), "board-1", CreateInput{Name: "Sprint 1", StartsAt: &start, EndsAt: &end})
	if err != nil {
		t.Fatal(err)
	}
	repo.tasks[c.ID] = []dcycle.Task{
		{ID: "t1", StateKey: "done", UpdatedAt: day(2026, 1, 3)},
		{ID: "t2", StateKey: "backlog", UpdatedAt: day(2026, 1, 3)},
	}

	bd, err := svc.Burndown(testContext(), c.ID)
	if err != nil {
		t.Fatalf("burndown: %v", err)
	}
	if bd.Committed != 2 || bd.Completed != 1 || len(bd.Points) == 0 {
		t.Errorf("burndown = %+v", bd)
	}

	v, err := svc.Velocity(testContext(), "board-1")
	if err != nil {
		t.Fatalf("velocity: %v", err)
	}
	if v.BoardID != "board-1" || len(v.Cycles) != 1 || v.Cycles[0].Completed != 1 {
		t.Errorf("velocity = %+v", v)
	}
}

func (allowAll) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}
