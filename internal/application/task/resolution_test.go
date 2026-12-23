package task_test

import (
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// resolutionWorkflow has an active state and a terminal "done" state whose
// transition can require a resolution.
func resolutionWorkflow(requireResolution bool) *dworkflow.Definition {
	return &dworkflow.Definition{
		ID: "cfg-resolution", TenantID: "t1", Key: "software_dev", Version: 1,
		Document: dworkflow.DefinitionDocument{
			Name: "resolution", InitialState: "backlog",
			States: []dworkflow.State{
				{Key: "backlog", IsInitial: true, Category: dworkflow.CategoryOpen},
				{Key: "in_progress", Category: dworkflow.CategoryActive},
				{Key: "done", IsTerminal: true, Category: dworkflow.CategoryDone},
				{Key: "dropped", IsTerminal: true, Category: dworkflow.CategoryCancelled},
			},
			Transitions: []dworkflow.Transition{
				{Key: "start", FromKey: "backlog", ToKey: "in_progress", Label: "Start"},
				{Key: "finish", FromKey: "backlog", ToKey: "done", Label: "Finish", RequireResolution: requireResolution},
				{Key: "drop", FromKey: "backlog", ToKey: "dropped", Label: "Drop"},
			},
		},
	}
}

func seedResolutionTask(f *taskFixture) {
	seedReviewTask(f)
	f.repo.created = append(f.repo.created, &dtask.Task{
		ID: "task-2", TenantID: "t1", WorkspaceID: "w1", TypeKey: "task",
		Title: "Original", WorkflowKey: "software_dev", StateKey: "backlog",
		Tags: []string{}, AssigneeIDs: []string{}, Version: 1,
	})
}

func TestTerminalTransitionRequiresResolution(t *testing.T) {
	f := newTaskFixture()
	seedResolutionTask(f)
	f.wf.def = resolutionWorkflow(true)

	_, err := f.svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{TransitionKey: "finish"})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation error without a resolution, got %v", err)
	}

	_, err = f.svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{TransitionKey: "finish", Resolution: "duplicate"})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation error for a duplicate without a link, got %v", err)
	}

	got, err := f.svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{
		TransitionKey: "finish", Resolution: "duplicate", DuplicateOfTaskID: "task-2",
	})
	if err != nil {
		t.Fatalf("transition with duplicate resolution: %v", err)
	}
	if got.Resolution != "duplicate" || got.DuplicateOfTaskID == nil || *got.DuplicateOfTaskID != "task-2" {
		t.Fatalf("resolution not recorded: %+v", got)
	}
	if got.ResolvedAt == nil {
		t.Fatalf("resolved_at not set: %+v", got)
	}
}

func TestTerminalTransitionDefaultsResolution(t *testing.T) {
	f := newTaskFixture()
	seedResolutionTask(f)
	f.wf.def = resolutionWorkflow(false)

	done, err := f.svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{TransitionKey: "finish"})
	if err != nil {
		t.Fatalf("transition: %v", err)
	}
	if done.Resolution != "completed" {
		t.Fatalf("resolution = %q, want completed", done.Resolution)
	}

	f2 := newTaskFixture()
	seedResolutionTask(f2)
	f2.wf.def = resolutionWorkflow(false)
	dropped, err := f2.svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{TransitionKey: "drop"})
	if err != nil {
		t.Fatalf("transition: %v", err)
	}
	if dropped.Resolution != "cancelled" {
		t.Fatalf("resolution = %q, want cancelled", dropped.Resolution)
	}
}

func TestResolutionRejectedOnNonTerminalTransition(t *testing.T) {
	f := newTaskFixture()
	seedResolutionTask(f)
	f.wf.def = resolutionWorkflow(false)

	_, err := f.svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{TransitionKey: "start", Resolution: "completed"})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation error, got %v", err)
	}
}
