package task_test

import (
	"context"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// triageRepo keeps tasks by id so the triage flow can read and update them.
type triageRepo struct {
	*fakeTaskRepo
	tasks map[string]*dtask.Task
}

func newTriageRepo(tasks ...*dtask.Task) *triageRepo {
	r := &triageRepo{fakeTaskRepo: &fakeTaskRepo{}, tasks: map[string]*dtask.Task{}}
	for _, t := range tasks {
		r.tasks[t.ID] = t
	}
	return r
}

func (r *triageRepo) Get(_ context.Context, tenantID, taskID string) (*dtask.Task, error) {
	t, ok := r.tasks[taskID]
	if !ok || t.TenantID != tenantID {
		return nil, apperrors.NotFound("task not found")
	}
	cp := *t
	return &cp, nil
}

func (r *triageRepo) Update(_ context.Context, t *dtask.Task, expectedVersion int) error {
	current, ok := r.tasks[t.ID]
	if !ok {
		return apperrors.NotFound("task not found")
	}
	if current.Version != expectedVersion {
		return apperrors.ConcurrencyConflict("version conflict")
	}
	cp := *t
	r.tasks[t.ID] = &cp
	return nil
}

func triageFixture(tasks ...*dtask.Task) (*apptask.Service, *triageRepo, *fakeEvents) {
	repo := newTriageRepo(tasks...)
	events := &fakeEvents{}
	svc := apptask.NewService(repo, &fakeWorkflows{def: workflowDefinition()},
		&fakeTaskTypes{types: map[string]*dtask.TaskType{"task": {Key: "task", WorkflowKey: "software_dev", Active: true}}},
		&allowEnforcer{}, events, &passthroughTx{}, nil)
	return svc, repo, events
}

func pendingTask(id string) *dtask.Task {
	return &dtask.Task{
		ID: id, TenantID: "t1", WorkspaceID: "w1", Title: "Incoming " + id,
		TriageState: dtask.TriagePending, Version: 1,
	}
}

func TestTriageAcceptMovesCardOutOfInbox(t *testing.T) {
	incoming := pendingTask("task-1")
	svc, repo, events := triageFixture(incoming)

	batch, err := svc.Triage(identityCtx(), "t1", apptask.TriageInput{
		Action: dtask.TriageActionAccept, TaskIDs: []string{"task-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if batch.Succeeded != 1 || batch.Failed != 0 {
		t.Fatalf("batch = %+v, want one success", batch)
	}
	got := repo.tasks["task-1"]
	if got.TriageState != dtask.TriageAccepted || got.TriagedAt == nil || got.TriagedBy != "u1" {
		t.Fatalf("task after accept = %+v", got)
	}
	if got.Version != 2 {
		t.Fatalf("version = %d, want 2", got.Version)
	}
	if len(events.published) != 2 || events.published[0].Type != "task.updated" || events.published[1].Type != "task.triaged" {
		t.Fatalf("events = %+v", events.published)
	}
}

func TestTriageAssignSetsAssigneesAndPublishesAssignment(t *testing.T) {
	svc, repo, events := triageFixture(pendingTask("task-1"))

	batch, err := svc.Triage(identityCtx(), "t1", apptask.TriageInput{
		Action: dtask.TriageActionAssign, TaskIDs: []string{"task-1"},
		AssigneeIDs: []string{"agent-1", "agent-1", " "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if batch.Succeeded != 1 {
		t.Fatalf("batch = %+v", batch)
	}
	got := repo.tasks["task-1"]
	if got.TriageState != dtask.TriageAssigned || len(got.AssigneeIDs) != 1 || got.AssigneeIDs[0] != "agent-1" {
		t.Fatalf("task after assign = %+v", got)
	}
	if last := events.published[len(events.published)-1].Type; last != "task.assigned" {
		t.Fatalf("last event = %s, want task.assigned", last)
	}
}

func TestTriageDuplicateLinksTheOriginal(t *testing.T) {
	original := pendingTask("task-original")
	original.TriageState = dtask.TriageAccepted
	svc, repo, _ := triageFixture(pendingTask("task-dup"), original)

	batch, err := svc.Triage(identityCtx(), "t1", apptask.TriageInput{
		Action: dtask.TriageActionDuplicate, TaskIDs: []string{"task-dup"},
		DuplicateOfTaskID: "task-original",
	})
	if err != nil {
		t.Fatal(err)
	}
	if batch.Succeeded != 1 {
		t.Fatalf("batch = %+v", batch)
	}
	got := repo.tasks["task-dup"]
	if got.TriageState != dtask.TriageDuplicate || got.DuplicateOfTaskID == nil || *got.DuplicateOfTaskID != "task-original" {
		t.Fatalf("task after duplicate = %+v", got)
	}
}

func TestTriageDeclineRequiresANote(t *testing.T) {
	svc, repo, _ := triageFixture(pendingTask("task-1"))

	if _, err := svc.Triage(identityCtx(), "t1", apptask.TriageInput{
		Action: dtask.TriageActionDecline, TaskIDs: []string{"task-1"},
	}); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("err = %v, want validation", err)
	}

	batch, err := svc.Triage(identityCtx(), "t1", apptask.TriageInput{
		Action: dtask.TriageActionDecline, TaskIDs: []string{"task-1"}, Note: "not reproducible",
	})
	if err != nil {
		t.Fatal(err)
	}
	if batch.Succeeded != 1 {
		t.Fatalf("batch = %+v", batch)
	}
	got := repo.tasks["task-1"]
	if got.TriageState != dtask.TriageDeclined || got.TriageNote != "not reproducible" {
		t.Fatalf("task after decline = %+v", got)
	}
}

func TestTriageBulkKeepsGoodDecisionsAndReportsTheRest(t *testing.T) {
	already := pendingTask("task-done")
	already.TriageState = dtask.TriageAccepted
	svc, repo, _ := triageFixture(pendingTask("task-new"), already)

	batch, err := svc.Triage(identityCtx(), "t1", apptask.TriageInput{
		Action: dtask.TriageActionAccept, TaskIDs: []string{"task-new", "task-done", "task-missing"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if batch.Succeeded != 1 || batch.Failed != 2 || len(batch.Results) != 3 {
		t.Fatalf("batch = %+v", batch)
	}
	if repo.tasks["task-new"].TriageState != dtask.TriageAccepted {
		t.Fatal("pending card was not accepted")
	}
	if repo.tasks["task-done"].TriageState != dtask.TriageAccepted {
		t.Fatal("already triaged card changed")
	}
	if batch.Results[1].Code == "" || batch.Results[2].Code == "" {
		t.Fatalf("failures carry no code: %+v", batch.Results)
	}
}

func TestTriageIsNotAppliedToAnAlreadyTriagedCard(t *testing.T) {
	done := pendingTask("task-done")
	done.TriageState = dtask.TriageAssigned
	svc, _, _ := triageFixture(done)

	batch, err := svc.Triage(identityCtx(), "t1", apptask.TriageInput{
		Action: dtask.TriageActionAccept, TaskIDs: []string{"task-done"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if batch.Failed != 1 || batch.Results[0].Code != string(apperrors.CodeConflict) {
		t.Fatalf("batch = %+v, want a conflict", batch)
	}
}

func TestTriageIdentityIsRequired(t *testing.T) {
	svc, _, _ := triageFixture(pendingTask("task-1"))
	_, err := svc.Triage(context.Background(), "t1",
		apptask.TriageInput{Action: dtask.TriageActionAccept, TaskIDs: []string{"task-1"}})
	if !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Fatalf("err = %v, want unauthorized", err)
	}
}
