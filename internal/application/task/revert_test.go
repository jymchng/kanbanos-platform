package task_test

import (
	"context"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

type revertRepo struct {
	*fakeTaskRepo
	task *dtask.Task
}

func (r *revertRepo) Get(_ context.Context, tenantID, taskID string) (*dtask.Task, error) {
	if r.task == nil || r.task.TenantID != tenantID || r.task.ID != taskID {
		return nil, apperrors.NotFound("task not found")
	}
	cp := *r.task
	return &cp, nil
}

func (r *revertRepo) Update(_ context.Context, t *dtask.Task, expectedVersion int) error {
	if r.task == nil || r.task.Version != expectedVersion {
		return apperrors.ConcurrencyConflict("version conflict")
	}
	cp := *t
	r.task = &cp
	return nil
}

type revertWorkflows struct {
	*fakeWorkflows
	history []dworkflow.History
}

func (r *revertWorkflows) ListHistory(context.Context, string, string) ([]dworkflow.History, error) {
	return r.history, nil
}

func revertTask(state string, version int) *dtask.Task {
	return &dtask.Task{
		ID: "task-1", TenantID: "t1", WorkspaceID: "w1", BoardID: ptr("b1"),
		Title: "Revert me", WorkflowKey: "software_dev", StateKey: state, Version: version,
	}
}

func ptr(v string) *string { return &v }

func newRevertService(task *dtask.Task, history []dworkflow.History, enf apptask.Enforcer) (*apptask.Service, *revertRepo, *revertWorkflows, *fakeEvents) {
	repo := &revertRepo{fakeTaskRepo: &fakeTaskRepo{}, task: task}
	wf := &revertWorkflows{fakeWorkflows: &fakeWorkflows{def: workflowDefinition()}, history: history}
	events := &fakeEvents{}
	return apptask.NewService(repo, wf, &fakeTaskTypes{}, enf, events, &passthroughTx{}, nil), repo, wf, events
}

func TestRevertStateMovesBackWithVersionCheck(t *testing.T) {
	task := revertTask("done", 3)
	history := []dworkflow.History{{ID: "h1", TenantID: "t1", TaskID: "task-1", FromState: "backlog", ToState: "done"}}
	svc, repo, wf, events := newRevertService(task, history, &allowEnforcer{})

	got, err := svc.RevertState(identityCtx(), "t1", "task-1", apptask.RevertInput{
		HistoryID: "h1", ExpectedVersion: 3, Reason: "mis-clicked the wrong column",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.StateKey != "backlog" || got.Version != 4 || repo.task.StateKey != "backlog" {
		t.Fatalf("reverted task = %+v (stored %+v)", got, repo.task)
	}
	if len(wf.recorded) != 1 || wf.recorded[0].from != "done" || wf.recorded[0].to != "backlog" ||
		wf.recorded[0].key != "revert" || wf.recorded[0].note != "mis-clicked the wrong column" {
		t.Fatalf("recorded transition = %+v", wf.recorded)
	}
	if len(events.published) != 1 || events.published[0].Type != "task.reverted" {
		t.Fatalf("events = %+v", events.published)
	}
}

func TestRevertStateRefusesStaleVersion(t *testing.T) {
	task := revertTask("done", 5)
	history := []dworkflow.History{{ID: "h1", FromState: "backlog", ToState: "done"}}
	svc, repo, _, events := newRevertService(task, history, &allowEnforcer{})

	_, err := svc.RevertState(identityCtx(), "t1", "task-1", apptask.RevertInput{
		HistoryID: "h1", ExpectedVersion: 4, Reason: "stale attempt",
	})
	if !apperrors.Is(err, apperrors.CodeConcurrencyConflict) {
		t.Fatalf("err = %v, want concurrency conflict", err)
	}
	if repo.task.StateKey != "done" || repo.task.Version != 5 || len(events.published) != 0 {
		t.Fatalf("stale revert changed the task: %+v", repo.task)
	}
}

func TestRevertStateValidatesReasonHistoryAndState(t *testing.T) {
	svc, _, _, _ := newRevertService(revertTask("done", 1),
		[]dworkflow.History{{ID: "h1", FromState: "backlog", ToState: "done"}}, &allowEnforcer{})
	if _, err := svc.RevertState(identityCtx(), "t1", "task-1", apptask.RevertInput{
		HistoryID: "h1", ExpectedVersion: 1, Reason: "x",
	}); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("short reason err = %v", err)
	}
	if _, err := svc.RevertState(identityCtx(), "t1", "task-1", apptask.RevertInput{
		HistoryID: "missing", ExpectedVersion: 1, Reason: "valid reason",
	}); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Fatalf("missing history err = %v", err)
	}
	svc, _, _, _ = newRevertService(revertTask("done", 1),
		[]dworkflow.History{{ID: "h1", FromState: "", ToState: "backlog"}}, &allowEnforcer{})
	if _, err := svc.RevertState(identityCtx(), "t1", "task-1", apptask.RevertInput{
		HistoryID: "h1", ExpectedVersion: 1, Reason: "valid reason",
	}); !apperrors.Is(err, apperrors.CodeInvalidTransition) {
		t.Fatalf("first-entry err = %v", err)
	}
}

func TestRevertStateRequiresTransitionPermission(t *testing.T) {
	svc, _, _, _ := newRevertService(revertTask("done", 1),
		[]dworkflow.History{{ID: "h1", FromState: "backlog", ToState: "done"}}, &denyEnforcer{})
	_, err := svc.RevertState(identityCtx(), "t1", "task-1", apptask.RevertInput{
		HistoryID: "h1", ExpectedVersion: 1, Reason: "valid reason",
	})
	if !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("err = %v, want forbidden", err)
	}
}
