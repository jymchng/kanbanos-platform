// Package eventsteps handles an event in steps that fail one by one. A part
// that fails is kept and tried again, while the rest of the event is done.
package eventsteps

import (
	"context"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/clock"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

const (
	// maxAttempts is how often a part is tried before it waits for a person.
	maxAttempts  = 8
	firstPause   = time.Minute
	longestPause = 6 * time.Hour
)

// pause returns how long to wait after a number of failed attempts: 1, 4, 16
// and 64 minutes, then up to 6 hours, about 18 hours in all.
func pause(attempts int) time.Duration {
	d := firstPause
	for ; attempts > 1 && d < longestPause; attempts-- {
		d *= 4
	}
	return min(d, longestPause)
}

// Queue keeps the failed parts.
type Queue interface {
	// InPart undoes what fn wrote in the transaction of ctx when it fails, and
	// leaves the rest of the transaction usable.
	InPart(ctx context.Context, fn func(ctx context.Context) error) error
	// InSteps runs fn in a transaction in which InPart works.
	InSteps(ctx context.Context, fn func(ctx context.Context) error) error
	// KeepStepFailure stores a part that failed for the first time. An error
	// means that the event as a whole must not count as handled.
	KeepStepFailure(ctx context.Context, f devent.StepFailure, next time.Time, cause error) error
	// ClaimStepFailure returns the part that has been due the longest, or nil,
	// and keeps other workers from it until the transaction ends.
	ClaimStepFailure(ctx context.Context, now time.Time) (*devent.StepFailure, error)
	// PostponeStepFailure records another failed attempt.
	PostponeStepFailure(ctx context.Context, f devent.StepFailure, next time.Time, givenUp bool, cause error) error
	DeleteStepFailure(ctx context.Context, id string) error
}

// Step handles one aspect of an event. It writes only through ctx, and only
// within devent.Part.
type Step struct {
	Name string
	Run  func(ctx context.Context, evt devent.Event) error
}

// Handler runs the steps of events, for the worker.
type Handler struct {
	queue Queue
	steps []Step
	// failed is told about every failure, with the full error.
	failed func(ctx context.Context, f devent.StepFailure, givenUp bool, err error)
}

func NewHandler(queue Queue, failed func(ctx context.Context, f devent.StepFailure, givenUp bool, err error), steps ...Step) *Handler {
	return &Handler{queue: queue, steps: steps, failed: failed}
}

// Handle runs every step of an event once, in the event's transaction. An error
// means that a failure could not even be kept, so the event must stay
// unhandled.
func (h *Handler) Handle(ctx context.Context, evt devent.Event) error {
	for _, step := range h.steps {
		if err := h.run(ctx, step, evt); err != nil {
			return err
		}
	}
	return nil
}

// run runs a step and keeps what fails.
func (h *Handler) run(ctx context.Context, step Step, evt devent.Event) error {
	keep := func(ctx context.Context, part string, cause error) error {
		if err := ctx.Err(); err != nil {
			return err // the worker stops: nothing has failed
		}
		f := devent.StepFailure{Event: evt, Step: step.Name, Part: part, Attempts: 1}
		h.failed(ctx, f, false, cause)
		return h.queue.KeepStepFailure(ctx, f, clock.Now().Add(pause(1)), cause)
	}
	var unkept error
	err := step.Run(devent.WithPartRunner(ctx, func(ctx context.Context, part string, fn func(context.Context) error) error {
		if unkept != nil {
			return unkept
		}
		if err := h.part(ctx, fn); err != nil {
			unkept = keep(ctx, part, err)
		}
		return unkept
	}), evt)
	if unkept != nil {
		return unkept
	}
	if err != nil {
		return keep(ctx, "", err)
	}
	return nil
}

func (h *Handler) part(ctx context.Context, fn func(context.Context) error) error {
	return h.queue.InPart(devent.WithPartRunner(ctx, nil), fn)
}

// retry runs a kept part again. Without a part it is the whole step, whose
// parts then fail and are kept one by one.
func (h *Handler) retry(ctx context.Context, f devent.StepFailure) error {
	for _, step := range h.steps {
		if step.Name != f.Step {
			continue
		}
		if f.Part == "" {
			return h.retryWhole(ctx, step, f.Event)
		}
		return step.Run(devent.WithPartRunner(ctx, func(ctx context.Context, part string, fn func(context.Context) error) error {
			if part != f.Part {
				return nil
			}
			return h.part(ctx, fn)
		}), f.Event)
	}
	return apperrors.Validation("this version has no step %q", f.Step)
}

// retryWhole differs from run in that a failure outside of the parts, or of a
// step that is a single part, counts for the failure that is there already.
func (h *Handler) retryWhole(ctx context.Context, step Step, evt devent.Event) error {
	return step.Run(devent.WithPartRunner(ctx, func(ctx context.Context, part string, fn func(context.Context) error) error {
		err := h.part(ctx, fn)
		if err == nil || part == "" || ctx.Err() != nil {
			return err
		}
		f := devent.StepFailure{Event: evt, Step: step.Name, Part: part, Attempts: 1}
		h.failed(ctx, f, false, err)
		return h.queue.KeepStepFailure(ctx, f, clock.Now().Add(pause(1)), err)
	}), evt)
}

// RetryDue tries up to limit parts that are due and returns how many it tried.
// Each has a transaction of its own: a worker that stops leaves the part as it
// was.
func (h *Handler) RetryDue(ctx context.Context, limit int) (int, error) {
	for n := range limit {
		if found, err := h.retryNext(ctx); err != nil || !found {
			return n, err
		}
	}
	return limit, nil
}

func (h *Handler) retryNext(ctx context.Context) (found bool, err error) {
	var claimed *devent.StepFailure
	var cause error // why the attempt failed
	postpone := func(ctx context.Context, err error) error {
		cause = err
		f := *claimed
		f.Attempts++
		return h.queue.PostponeStepFailure(ctx, f, clock.Now().Add(pause(f.Attempts)), f.Attempts >= maxAttempts, err)
	}
	err = h.queue.InSteps(ctx, func(ctx context.Context) error {
		var err error
		if claimed, err = h.queue.ClaimStepFailure(ctx, clock.Now()); err != nil || claimed == nil {
			return err
		}
		switch err := h.retry(ctx, *claimed); {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			return postpone(ctx, err)
		}
		return h.queue.DeleteStepFailure(ctx, claimed.ID)
	})
	// That all database connections were in use says nothing about the part.
	if err != nil && claimed != nil && ctx.Err() == nil && !apperrors.Is(err, apperrors.CodeUnavailable) {
		// The connection was lost, or there was a deadlock. Counting that keeps
		// this part from being the first one due for ever.
		err = postpone(ctx, err)
	}
	if cause != nil && err == nil {
		f := *claimed
		f.Attempts++
		h.failed(ctx, f, f.Attempts >= maxAttempts, cause)
	}
	return claimed != nil, err
}

// AdminRepository reads and restarts the failed parts of one tenant. An empty
// step or event type stands for all.
type AdminRepository interface {
	MissingSchema(ctx context.Context) ([]string, error)
	SumStepFailures(ctx context.Context, tenantID string) ([]devent.StepFailures, error)
	RestartStepFailures(ctx context.Context, tenantID, step, eventType string, now time.Time) (int64, error)
	DismissStepFailures(ctx context.Context, tenantID, step, eventType string) (int64, error)
}

// Service shows failed parts to the administrators of a tenant.
type Service struct {
	repo     AdminRepository
	enforcer apppolicy.Enforcer
}

func NewService(repo AdminRepository, enforcer apppolicy.Enforcer) *Service {
	return &Service{repo: repo, enforcer: enforcer}
}

func (s *Service) authorize(ctx context.Context, tenantID string) error {
	return apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionConfigure, "event_step", tenantID)
}

// Overview is what administrators should know about failed events.
type Overview struct {
	Failures []devent.StepFailures `json:"failures"`
	// MissingSchema names tables and columns that the database lacks, the usual
	// cause when many steps fail.
	MissingSchema []string `json:"missing_schema"`
}

// Overview sums up what failed, by step and event type.
func (s *Service) Overview(ctx context.Context, tenantID string) (Overview, error) {
	if err := s.authorize(ctx, tenantID); err != nil {
		return Overview{}, err
	}
	out := Overview{Failures: []devent.StepFailures{}, MissingSchema: []string{}}
	missing, err := s.repo.MissingSchema(ctx)
	if err != nil {
		return out, err
	}
	out.MissingSchema = append(out.MissingSchema, missing...)
	failures, err := s.repo.SumStepFailures(ctx, tenantID)
	if err != nil && len(missing) == 0 { // otherwise it may be its own table
		return out, err
	}
	out.Failures = append(out.Failures, failures...)
	return out, nil
}

// Restart lets the worker try parts again that it had given up, as if they had
// just failed for the first time.
func (s *Service) Restart(ctx context.Context, tenantID, step, eventType string) (int64, error) {
	if err := s.authorize(ctx, tenantID); err != nil {
		return 0, err
	}
	return s.repo.RestartStepFailures(ctx, tenantID, step, eventType, clock.Now())
}

// Dismiss deletes parts that were given up. They are never done.
func (s *Service) Dismiss(ctx context.Context, tenantID, step, eventType string) (int64, error) {
	if err := s.authorize(ctx, tenantID); err != nil {
		return 0, err
	}
	return s.repo.DismissStepFailures(ctx, tenantID, step, eventType)
}
