package task_test

import (
	"context"
	"testing"
	"time"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func (f *fakeTaskRepo) CreateMilestone(_ context.Context, m *dtask.Milestone) error {
	f.milestones = append(f.milestones, m)
	return nil
}

func (f *fakeTaskRepo) GetMilestone(_ context.Context, tenantID, milestoneID string) (*dtask.Milestone, error) {
	for _, m := range f.milestones {
		if m.ID == milestoneID && m.TenantID == tenantID {
			return m, nil
		}
	}
	return nil, apperrors.NotFound("milestone %q not found", milestoneID)
}

func (f *fakeTaskRepo) ListMilestones(_ context.Context, tenantID, workspaceID string) ([]dtask.Milestone, error) {
	out := []dtask.Milestone{}
	for _, m := range f.milestones {
		if m.TenantID == tenantID && m.WorkspaceID == workspaceID {
			out = append(out, *m)
		}
	}
	return out, nil
}

func (f *fakeTaskRepo) UpdateMilestone(_ context.Context, m *dtask.Milestone) error {
	for i := range f.milestones {
		if f.milestones[i].ID == m.ID {
			f.milestones[i] = m
			return nil
		}
	}
	return apperrors.NotFound("milestone %q not found", m.ID)
}

func (f *fakeTaskRepo) DeleteMilestone(_ context.Context, _, milestoneID string) error {
	for i := range f.milestones {
		if f.milestones[i].ID == milestoneID {
			f.milestones = append(f.milestones[:i], f.milestones[i+1:]...)
			return nil
		}
	}
	return nil
}

func (f *fakeTaskRepo) AssignMilestone(_ context.Context, _, milestoneID, taskID string) error {
	for _, t := range f.created {
		if t.ID == taskID {
			id := milestoneID
			t.MilestoneID = &id
		}
	}
	return nil
}

func (f *fakeTaskRepo) UnassignMilestone(_ context.Context, _, _, taskID string) error {
	for _, t := range f.created {
		if t.ID == taskID {
			t.MilestoneID = nil
		}
	}
	return nil
}

func (f *fakeTaskRepo) MilestoneTasks(_ context.Context, _, milestoneID string) ([]dtask.Task, error) {
	out := []dtask.Task{}
	for _, t := range f.created {
		if t.MilestoneID != nil && *t.MilestoneID == milestoneID {
			out = append(out, *t)
		}
	}
	return out, nil
}

func (f *fakeTaskRepo) MilestoneClosedTaskIDs(context.Context, string, string) ([]string, error) {
	return f.closedMilestoneTaskIDs, nil
}

func milestoneFixture(t *testing.T) (*taskFixture, *dtask.Milestone) {
	t.Helper()
	f := newTaskFixture()
	seedReviewTask(f)
	f.repo.created = append(f.repo.created, &dtask.Task{ID: "task-2", TenantID: "t1", WorkspaceID: "w1", Title: "Second", Version: 1})
	m, err := f.svc.CreateMilestone(identityCtx(), "t1", apptask.MilestoneInput{
		WorkspaceID: "w1", Name: "v1.0", Version: "1.0.0",
	})
	if err != nil {
		t.Fatalf("create milestone: %v", err)
	}
	return f, m
}

func TestAssignMilestoneRequiresSameWorkspace(t *testing.T) {
	f, m := milestoneFixture(t)

	if _, err := f.svc.AssignTaskToMilestone(identityCtx(), "t1", m.ID, "task-1"); err != nil {
		t.Fatalf("assign: %v", err)
	}
	got, err := f.svc.GetMilestone(identityCtx(), "t1", m.ID)
	if err != nil {
		t.Fatalf("get milestone: %v", err)
	}
	if got == nil {
		t.Fatal("milestone missing")
	}

	f.createdWorkspaceMismatch(t)
}

// createdWorkspaceMismatch seeds a task in another workspace and expects the
// assignment to be rejected.
func (f *taskFixture) createdWorkspaceMismatch(t *testing.T) {
	t.Helper()
	other := &dtask.Task{ID: "task-other", TenantID: "t1", WorkspaceID: "w2", Title: "Elsewhere", Version: 1}
	f.repo.created = append(f.repo.created, other)
	m := f.repo.milestones[0]
	if _, err := f.svc.AssignTaskToMilestone(identityCtx(), "t1", m.ID, "task-other"); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected workspace mismatch validation, got %v", err)
	}
}

func TestMilestoneReleaseNotesSplitClosedAndOpen(t *testing.T) {
	f, m := milestoneFixture(t)
	if _, err := f.svc.AssignTaskToMilestone(identityCtx(), "t1", m.ID, "task-1"); err != nil {
		t.Fatalf("assign: %v", err)
	}
	if _, err := f.svc.AssignTaskToMilestone(identityCtx(), "t1", m.ID, "task-2"); err != nil {
		t.Fatalf("assign second: %v", err)
	}
	f.repo.closedMilestoneTaskIDs = []string{"task-1"}

	notes, err := f.svc.MilestoneReleaseNotes(identityCtx(), "t1", m.ID)
	if err != nil {
		t.Fatalf("release notes: %v", err)
	}
	if len(notes.Closed) != 1 || notes.Closed[0].ID != "task-1" {
		t.Fatalf("closed = %+v", notes.Closed)
	}
	if len(notes.Open) != 1 || notes.Open[0].ID != "task-2" {
		t.Fatalf("open = %+v", notes.Open)
	}
}

func TestMilestoneOverdueNeedsOpenCardsAndDueDate(t *testing.T) {
	past := time.Now().Add(-24 * time.Hour)
	m := dtask.Milestone{DueDate: &past, Open: 2}
	m.ComputeOverdue(time.Now())
	if !m.Overdue {
		t.Fatal("expected overdue with an open card and a past due date")
	}
	m.Open = 0
	m.ComputeOverdue(time.Now())
	if m.Overdue {
		t.Fatal("a fully closed milestone is not overdue")
	}
	m.Open = 1
	closed := time.Now()
	m.ClosedAt = &closed
	m.ComputeOverdue(time.Now())
	if m.Overdue {
		t.Fatal("a closed milestone is not overdue")
	}
}
