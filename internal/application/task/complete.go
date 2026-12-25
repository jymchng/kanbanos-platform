package task

import (
	"context"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// CompleteInput carries what a completing transition may ask for.
type CompleteInput struct {
	Note              string `json:"note"`
	Resolution        string `json:"resolution"`
	DuplicateOfTaskID string `json:"duplicate_of_task_id"`
}

// CompleteTask moves a task to a finished state in one step (convenience for
// agent completion flows). It never cancels a card: that needs a reason and
// its own permission, so it has its own operation. A cancelled or archived card
// is refused: Transition would reopen it instead.
func (s *Service) CompleteTask(ctx context.Context, tenantID, taskID string, in CompleteInput) (*dtask.Task, error) {
	t, err := s.repo.Get(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionTransition, taskResource(t)); err != nil {
		return nil, err
	}
	wf, err := s.workflows.GetPublished(ctx, tenantID, t.WorkflowKey)
	if err != nil {
		return nil, err
	}
	if IsCancelledTask(wf, t) {
		return nil, apperrors.InvalidTransition("the task is cancelled, so it cannot be completed; reopen it first").
			WithDetail("current_state", t.StateKey)
	}
	if t.ArchivedAt != nil {
		return nil, apperrors.InvalidTransition("the task is archived, so it cannot be completed; restore it first").
			WithDetail("current_state", t.StateKey)
	}
	key := completingTransition(wf, t.StateKey)
	if key == "" {
		return nil, apperrors.InvalidTransition("no transition to a completed state from %q", t.StateKey).
			WithDetail("current_state", t.StateKey)
	}
	return s.Transition(ctx, tenantID, taskID, TransitionInput{
		TransitionKey: key, Note: in.Note, Resolution: in.Resolution, DuplicateOfTaskID: in.DuplicateOfTaskID,
	})
}

// completingTransition picks the first transition into a terminal state of
// category done, else into any terminal state that is not a cancelled one.
func completingTransition(wf *dworkflow.Definition, stateKey string) string {
	fallback := ""
	for _, tr := range allowedTransitions(wf, stateKey) {
		target := findWorkflowState(wf, tr.ToKey)
		if target == nil || !target.IsTerminal || target.Category == dworkflow.CategoryCancelled {
			continue
		}
		if target.Category == dworkflow.CategoryDone {
			return tr.Key
		}
		if fallback == "" {
			fallback = tr.Key
		}
	}
	return fallback
}
