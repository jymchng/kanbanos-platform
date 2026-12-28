package automation

import (
	"context"
	"errors"
	"time"

	apptag "github.com/kanbanos/platform/internal/application/tag"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

const (
	// recordTimeout bounds writing a run's record once its caller is gone.
	recordTimeout = 10 * time.Second
	// maxRunTime bounds the actions of one run.
	maxRunTime = 10 * time.Minute
	// abandonedAfter is the age at which a running retry or replay belongs to a
	// process that was killed. It is far above maxRunTime, so that hosts whose
	// clocks differ do not end each other's runs.
	abandonedAfter = time.Hour
)

// recordContext keeps a run's record going when the caller disconnects or the
// worker stops. A run left in "running" would block every later retry.
func recordContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
}

// firstRunID follows retries and replays back to the run that an event or scan
// started. Its id identifies the side effects of the whole family, so that
// replaying a replay does not repeat a comment.
func (s *Service) firstRunID(ctx context.Context, run *dautomation.Run) (string, error) {
	for run.OriginRunID != "" {
		parent, err := s.repo.GetRun(ctx, run.TenantID, run.OriginRunID, dpolicy.ReadScope{All: true})
		if err != nil {
			return "", err
		}
		run = parent
	}
	return run.ID, nil
}

// failedActions plans the actions that failed in run. The run names them by
// position, so it refuses when the rule now has another action there.
func failedActions(def *dautomation.Definition, run *dautomation.Run) ([]plannedAction, error) {
	plans := []plannedAction{}
	for _, result := range run.ActionResults {
		if result.Status != "failed" {
			continue
		}
		if result.Index < 0 || result.Index >= len(def.Actions) {
			return nil, apperrors.Validation(
				"the rule changed since this run: action %d (%s) no longer exists, so it cannot be retried",
				result.Index+1, result.ActionType)
		}
		action := def.Actions[result.Index]
		if action.Type != result.ActionType {
			return nil, apperrors.Validation(
				"the rule changed since this run: action %d was %s and is now %s, so it cannot be retried",
				result.Index+1, result.ActionType, action.Type)
		}
		plans = append(plans, plannedAction{action: action, index: result.Index})
	}
	if len(plans) == 0 {
		return nil, apperrors.Validation("run %q has no failed actions to retry", run.ID)
	}
	return plans, nil
}

// ignoreNotTagged makes remove_tag repeatable: a card without the tag, for
// example when a run is replayed, is what the rule asked for. A tag that does
// not exist is another error and still fails the action.
func ignoreNotTagged(err error) error {
	if errors.Is(err, apptag.ErrNotTagged) {
		return nil
	}
	return err
}
