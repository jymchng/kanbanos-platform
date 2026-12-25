package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
)

// ScanDueDates runs the enabled due_date_approaching and due_date_exceeded
// rules for open cards that are due soon (dtask.DueSoon) or newly overdue
// (dtask.NewlyOverdue). It is safe to call repeatedly and from several workers:
// a rule's run is recorded under the card and due date before its actions
// start, and the database accepts that record once. A card held back by
// max_runs_per_hour or by the conditions is tried again by later scans while
// its due date is in the window. A rule that fails does not stop the others.
func (s *Service) ScanDueDates(ctx context.Context, now time.Time) error {
	soonFrom, soonUntil := dtask.DueSoon(now)
	overdueFrom, overdueUntil := dtask.NewlyOverdue(now)
	return errors.Join(
		s.scanDue(ctx, dautomation.TriggerDueDateApproaching, devent.TypeTaskDueApproaching, now, soonFrom, soonUntil),
		s.scanDue(ctx, dautomation.TriggerDueDateExceeded, devent.TypeTaskDueExceeded, now, overdueFrom, overdueUntil),
	)
}

func (s *Service) scanDue(ctx context.Context, trigger dautomation.TriggerType, eventType string, now, from, until time.Time) error {
	defs, err := s.repo.ListEnabledByTrigger(ctx, string(trigger))
	if err != nil {
		return err
	}
	var errs []error
	for i := range defs {
		if err := s.scanDueRule(ctx, &defs[i], eventType, now, from, until); err != nil {
			errs = append(errs, fmt.Errorf("automation %q: %w", defs[i].Key, err))
			if ctx.Err() != nil {
				break
			}
		}
	}
	return errors.Join(errs...)
}

func (s *Service) scanDueRule(ctx context.Context, def *dautomation.Definition, eventType string, now, from, until time.Time) error {
	tasks, err := s.repo.ListDueTasks(ctx, def, eventType, from, until)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		evt := dueEvent(task, eventType, now)
		payload := map[string]any{}
		if err := json.Unmarshal(evt.Payload, &payload); err != nil {
			return err
		}
		if !conditionsMatch(def.Conditions, payload, evt) {
			continue
		}
		// Counted again before each run: other workers take cards from the
		// same list in the same order.
		if limit := def.Policy.MaxRunsPerHour; limit > 0 {
			n, err := s.repo.CountRunsSince(ctx, def.ID, now.Add(-time.Hour))
			if err != nil {
				return err
			}
			if n >= limit {
				return nil
			}
		}
		if _, err := s.executeActions(ctx, def, evt, task.TriggerEvent, false); err != nil {
			// Another worker recorded this run first.
			if apperrors.Is(err, apperrors.CodeConflict) {
				continue
			}
			return err
		}
	}
	return nil
}

// dueEvent describes the due card to conditions and actions. Like a stale
// card's event it has no automation cause, so it starts a new chain; its actor
// is an assignee, whom send_notification addresses by default.
func dueEvent(task dautomation.DueTask, eventType string, now time.Time) devent.Event {
	actor := "system"
	if len(task.AssigneeIDs) > 0 {
		actor = task.AssigneeIDs[0]
	}
	return devent.Event{
		ID:            appid.NewID(),
		TenantID:      task.TenantID,
		Type:          eventType,
		AggregateType: "task",
		AggregateID:   task.ID,
		ActorType:     "system",
		ActorID:       actor,
		Payload:       mustJSON(task),
		OccurredAt:    now,
	}
}
