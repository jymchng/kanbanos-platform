package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
)

// scheduledEvent starts the trigger event of a scheduled run; the due time in
// UTC follows. Retries and replays repeat it.
const scheduledEvent = "scheduled:"

// previewRuns is how many due times a preview lists.
const previewRuns = 5

// SchedulePreview lists the next due times of a schedule, with the offset of
// its time zone.
type SchedulePreview struct {
	NextRuns []time.Time `json:"next_runs"`
}

// PreviewSchedule checks the config of a scheduled trigger and computes its next
// due times.
func (s *Service) PreviewSchedule(ctx context.Context, tenantID string, config json.RawMessage, now time.Time) (*SchedulePreview, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	schedule, err := dautomation.ParseSchedule(config, now)
	if err != nil {
		return nil, apperrors.Validation("%s", err)
	}
	return &SchedulePreview{NextRuns: schedule.NextRuns(now, previewRuns)}, nil
}

// ScanSchedules runs every enabled scheduled rule whose latest due time has no
// run yet. It is safe to call repeatedly and from several workers: the run is
// recorded under the due time before its actions start, and the database accepts
// that record once.
//
// inTx runs a function in one transaction in which a statement may fail without
// ending it. A run commits together with what its actions did, so a worker that
// stops halfway leaves nothing behind and the next scan starts the run afresh.
//
// Due times that passed while no worker was running are not made up, except the
// latest. A rule that fails does not stop the others.
func (s *Service) ScanSchedules(ctx context.Context, now time.Time, inTx func(context.Context, func(context.Context) error) error) error {
	defs, err := s.repo.ListEnabledByTrigger(ctx, string(dautomation.TriggerScheduled))
	if err != nil {
		return err
	}
	var errs []error
	for i := range defs {
		def := &defs[i]
		err := inTx(ctx, func(txCtx context.Context) error { return s.runSchedule(txCtx, def, now) })
		if err != nil {
			errs = append(errs, fmt.Errorf("automation %q: %w", def.Key, err))
			if ctx.Err() != nil {
				break
			}
		}
	}
	return errors.Join(errs...)
}

func (s *Service) runSchedule(ctx context.Context, def *dautomation.Definition, now time.Time) error {
	schedule, err := dautomation.ParseSchedule(def.Trigger.Config, now)
	if err != nil {
		return err
	}
	due, ok := schedule.Latest(def.ScheduledFrom, now)
	if !ok {
		return nil
	}
	if limit := def.Policy.MaxRunsPerHour; limit > 0 {
		n, err := s.repo.CountRunsSince(ctx, def.ID, now.Add(-time.Hour))
		if err != nil || n >= limit {
			return err
		}
	}
	name := scheduledEvent + due.UTC().Format(time.RFC3339)
	_, err = s.executeActions(ctx, def, devent.Event{
		ID:            appid.NewID(),
		TenantID:      def.TenantID,
		Type:          name,
		AggregateType: "automation",
		AggregateID:   def.ID,
		ActorType:     "system",
		ActorID:       "system",
		Payload:       mustJSON(map[string]any{"scheduled_for": due.UTC()}),
		OccurredAt:    now,
	}, name, false)
	// The run for this due time exists.
	if apperrors.Is(err, apperrors.CodeConflict) {
		return nil
	}
	return err
}
