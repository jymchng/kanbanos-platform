// Package cycle implements cycle (sprint) planning over a board: creating
// time boxes, assigning cards, rolling incomplete cards forward, and the
// burndown/velocity views.
package cycle

import (
	"context"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dcycle "github.com/kanbanos/platform/internal/domain/cycle"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// Repository abstracts cycle persistence.
type Repository interface {
	// InTx runs fn in one transaction that the repository joins through ctx.
	InTx(ctx context.Context, fn func(ctx context.Context) error) error

	Create(ctx context.Context, c *dcycle.Cycle) error
	Get(ctx context.Context, tenantID, cycleID string) (*dcycle.Cycle, error)
	ListByBoard(ctx context.Context, tenantID, boardID string) ([]dcycle.Cycle, error)
	Update(ctx context.Context, c *dcycle.Cycle) error
	Delete(ctx context.Context, tenantID, cycleID string) error

	// AssignTask puts one card on a cycle. ok is false when the card is not
	// on the cycle's board (or either does not exist in the tenant).
	AssignTask(ctx context.Context, tenantID, cycleID, taskID string) (ok bool, err error)
	ClearTaskCycle(ctx context.Context, tenantID, cycleID, taskID string) (ok bool, err error)
	// ListTasks returns the cards in the scope. A card that moved to another
	// board can still be in the cycle.
	ListTasks(ctx context.Context, tenantID, cycleID string, scope dpolicy.ReadScope) ([]dcycle.Task, error)
	MoveTasks(ctx context.Context, tenantID, fromCycleID, toCycleID string, taskIDs []string) (int, error)
}

// BoardSource resolves a board (implemented by the board service, which also
// checks that the caller may view it).
type BoardSource interface {
	Get(ctx context.Context, tenantID, boardID string) (*dboard.BoardDefinition, error)
}

// WorkflowSource resolves a published workflow definition.
type WorkflowSource interface {
	GetPublished(ctx context.Context, tenantID, key string) (*dworkflow.Definition, error)
}

// Enforcer is the authorization boundary.
type Enforcer = apppolicy.Reader

// Service implements cycle use cases.
type Service struct {
	repo      Repository
	boards    BoardSource
	workflows WorkflowSource
	enforcer  Enforcer
}

func NewService(repo Repository, boards BoardSource, workflows WorkflowSource, enforcer Enforcer) *Service {
	return &Service{repo: repo, boards: boards, workflows: workflows, enforcer: enforcer}
}

func boardResource(tenantID string, b *dboard.BoardDefinition) dpolicy.Resource {
	return dpolicy.Resource{
		Type:       "board",
		ID:         b.ID,
		TenantID:   tenantID,
		Attributes: map[string]any{"workspace_id": b.WorkspaceID},
		// Boards live in a workspace; they are not tenant administration.
		AnyMembership: true,
	}
}

// requireBoard loads the caller's board and checks an action on it.
func (s *Service) requireBoard(ctx context.Context, tenantID, boardID, action string) (*dboard.BoardDefinition, error) {
	board, err := s.boards.Get(ctx, tenantID, boardID)
	if err != nil {
		return nil, err
	}
	if err := apppolicy.Require(ctx, s.enforcer, action, boardResource(tenantID, board)); err != nil {
		return nil, err
	}
	return board, nil
}

func (s *Service) requireCycle(ctx context.Context, cycleID, action string) (*dcycle.Cycle, *dboard.BoardDefinition, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, nil, apperrors.Unauthorized("authentication required")
	}
	c, err := s.repo.Get(ctx, idn.TenantID, cycleID)
	if err != nil {
		return nil, nil, err
	}
	board, err := s.requireBoard(ctx, idn.TenantID, c.BoardID, action)
	if apperrors.Is(err, apperrors.CodeNotFound) {
		return nil, nil, apperrors.NotFound("cycle not found") // the caller may not read its board
	}
	if err != nil {
		return nil, nil, err
	}
	return c, board, nil
}

// CreateInput is the validated input for a new cycle.
type CreateInput struct {
	Name     string     `json:"name"`
	Goal     string     `json:"goal"`
	StartsAt *time.Time `json:"starts_at"`
	EndsAt   *time.Time `json:"ends_at"`
}

func (in CreateInput) applied(now time.Time) CreateInput {
	if in.StartsAt == nil {
		in.StartsAt = &now
	}
	if in.EndsAt == nil {
		end := now.Add(14 * 24 * time.Hour)
		in.EndsAt = &end
	}
	return in
}

func validateDates(startsAt, endsAt time.Time) error {
	if startsAt.IsZero() || endsAt.IsZero() {
		return apperrors.Validation("starts_at and ends_at are required")
	}
	if !endsAt.After(startsAt) {
		return apperrors.Validation("ends_at must be after starts_at")
	}
	return nil
}

// Create adds a cycle to a board.
func (s *Service) Create(ctx context.Context, boardID string, in CreateInput) (*dcycle.Cycle, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	board, err := s.requireBoard(ctx, idn.TenantID, boardID, dpolicy.ActionConfigure)
	if err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	if len(in.Goal) > 2000 {
		return nil, apperrors.Validation("goal must be at most 2000 characters")
	}
	now := clock.Now()
	in = in.applied(now)
	if err := validateDates(*in.StartsAt, *in.EndsAt); err != nil {
		return nil, err
	}
	c := &dcycle.Cycle{
		ID:        id.NewID(),
		TenantID:  idn.TenantID,
		BoardID:   board.ID,
		Name:      in.Name,
		Goal:      in.Goal,
		StartsAt:  *in.StartsAt,
		EndsAt:    *in.EndsAt,
		CreatedBy: appctx.ActorID(ctx),
		CreatedAt: now,
		UpdatedAt: now,
	}
	c.Status = c.EffectiveStatus(now)
	if err := s.repo.Create(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}

// List returns a board's cycles, oldest first.
func (s *Service) List(ctx context.Context, boardID string) ([]dcycle.Cycle, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if _, err := s.requireBoard(ctx, idn.TenantID, boardID, dpolicy.ActionView); err != nil {
		return nil, err
	}
	return s.repo.ListByBoard(ctx, idn.TenantID, boardID)
}

// UpdateInput carries optional cycle changes.
type UpdateInput struct {
	Name     *string        `json:"name"`
	Goal     *string        `json:"goal"`
	StartsAt *time.Time     `json:"starts_at"`
	EndsAt   *time.Time     `json:"ends_at"`
	Status   *dcycle.Status `json:"status"`
}

// Update edits a cycle's metadata.
func (s *Service) Update(ctx context.Context, cycleID string, in UpdateInput) (*dcycle.Cycle, error) {
	c, _, err := s.requireCycle(ctx, cycleID, dpolicy.ActionConfigure)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		if err := validate.RequiredString("name", *in.Name, 120); err != nil {
			return nil, err
		}
		c.Name = *in.Name
	}
	if in.Goal != nil {
		if len(*in.Goal) > 2000 {
			return nil, apperrors.Validation("goal must be at most 2000 characters")
		}
		c.Goal = *in.Goal
	}
	if in.StartsAt != nil {
		c.StartsAt = *in.StartsAt
	}
	if in.EndsAt != nil {
		c.EndsAt = *in.EndsAt
	}
	if err := validateDates(c.StartsAt, c.EndsAt); err != nil {
		return nil, err
	}
	if in.Status != nil {
		switch *in.Status {
		case dcycle.StatusPlanned, dcycle.StatusActive, dcycle.StatusCompleted:
			c.Status = *in.Status
		default:
			return nil, apperrors.Validation("unknown cycle status %q", *in.Status)
		}
	} else if c.Status != dcycle.StatusCompleted {
		c.Status = c.EffectiveStatus(clock.Now())
	}
	c.UpdatedAt = clock.Now()
	if err := s.repo.Update(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}

// Delete removes a cycle; its cards return to the backlog.
func (s *Service) Delete(ctx context.Context, cycleID string) error {
	c, _, err := s.requireCycle(ctx, cycleID, dpolicy.ActionConfigure)
	if err != nil {
		return err
	}
	return s.repo.Delete(ctx, c.TenantID, c.ID)
}

// Tasks lists the cards currently assigned to a cycle.
func (s *Service) Tasks(ctx context.Context, cycleID string) ([]dcycle.Task, error) {
	c, _, err := s.requireCycle(ctx, cycleID, dpolicy.ActionView)
	if err != nil {
		return nil, err
	}
	return s.readableTasks(ctx, c)
}

func (s *Service) readableTasks(ctx context.Context, c *dcycle.Cycle) ([]dcycle.Task, error) {
	scope, err := s.enforcer.ReadScope(ctx, c.TenantID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListTasks(ctx, c.TenantID, c.ID, scope)
}

// AssignTask puts a board card on a cycle.
func (s *Service) AssignTask(ctx context.Context, cycleID, taskID string) error {
	c, _, err := s.requireCycle(ctx, cycleID, dpolicy.ActionEdit)
	if err != nil {
		return err
	}
	ok, err := s.repo.AssignTask(ctx, c.TenantID, c.ID, taskID)
	if err != nil {
		return err
	}
	if !ok {
		return apperrors.NotFound("task not found on this cycle's board")
	}
	return nil
}

// UnassignTask removes a card from a cycle without deleting it.
func (s *Service) UnassignTask(ctx context.Context, cycleID, taskID string) error {
	c, _, err := s.requireCycle(ctx, cycleID, dpolicy.ActionEdit)
	if err != nil {
		return err
	}
	ok, err := s.repo.ClearTaskCycle(ctx, c.TenantID, c.ID, taskID)
	if err != nil {
		return err
	}
	if !ok {
		return apperrors.NotFound("task not found in this cycle")
	}
	return nil
}

// RollForwardResult reports where incomplete cards went.
type RollForwardResult struct {
	FromCycleID string `json:"from_cycle_id"`
	ToCycleID   string `json:"to_cycle_id"`
	Moved       int    `json:"moved"`
}

// RollForward closes a cycle and moves its incomplete cards to the next cycle
// (or targetCycleID when given). Cards in a done or cancelled state stay.
func (s *Service) RollForward(ctx context.Context, cycleID, targetCycleID string) (*RollForwardResult, error) {
	c, board, err := s.requireCycle(ctx, cycleID, dpolicy.ActionConfigure)
	if err != nil {
		return nil, err
	}
	cycles, err := s.repo.ListByBoard(ctx, c.TenantID, board.ID)
	if err != nil {
		return nil, err
	}
	var target *dcycle.Cycle
	if targetCycleID != "" {
		t, err := s.repo.Get(ctx, c.TenantID, targetCycleID)
		if err != nil {
			return nil, err
		}
		if t.BoardID != board.ID || t.ID == c.ID {
			return nil, apperrors.Validation("target cycle must be another cycle on the same board")
		}
		target = t
	} else {
		for i := range cycles {
			next := &cycles[i]
			if next.ID == c.ID || !next.StartsAt.After(c.StartsAt) {
				continue
			}
			if target == nil || next.StartsAt.Before(target.StartsAt) {
				target = next
			}
		}
		if target == nil {
			return nil, apperrors.Validation("no later cycle on this board to roll forward to")
		}
	}

	// All of them: a hidden card must not stay behind.
	tasks, err := s.repo.ListTasks(ctx, c.TenantID, c.ID, dpolicy.ReadScope{All: true})
	if err != nil {
		return nil, err
	}
	_, closed, err := s.outcomes(ctx, c.TenantID, board, tasks)
	if err != nil {
		return nil, err
	}
	var move []string
	for _, task := range tasks {
		if !closed[task.ID] {
			move = append(move, task.ID)
		}
	}
	moved := 0
	c.Status = dcycle.StatusCompleted
	c.UpdatedAt = clock.Now()
	err = s.repo.InTx(ctx, func(ctx context.Context) (err error) {
		if len(move) > 0 {
			if moved, err = s.repo.MoveTasks(ctx, c.TenantID, c.ID, target.ID, move); err != nil {
				return err
			}
		}
		return s.repo.Update(ctx, c)
	})
	if err != nil {
		return nil, err
	}
	return &RollForwardResult{FromCycleID: c.ID, ToCycleID: target.ID, Moved: moved}, nil
}

// Burndown returns the daily burndown of one cycle.
func (s *Service) Burndown(ctx context.Context, cycleID string) (*dcycle.Burndown, error) {
	c, board, err := s.requireCycle(ctx, cycleID, dpolicy.ActionView)
	if err != nil {
		return nil, err
	}
	tasks, err := s.readableTasks(ctx, c)
	if err != nil {
		return nil, err
	}
	done, _, err := s.outcomes(ctx, c.TenantID, board, tasks)
	if err != nil {
		return nil, err
	}
	bd := dcycle.ComputeBurndown(*c, tasks, done, clock.Now())
	return &bd, nil
}

// Velocity returns the per-cycle velocity history of a board.
func (s *Service) Velocity(ctx context.Context, boardID string) (*dcycle.Velocity, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	board, err := s.requireBoard(ctx, idn.TenantID, boardID, dpolicy.ActionView)
	if err != nil {
		return nil, err
	}
	cycles, err := s.repo.ListByBoard(ctx, idn.TenantID, board.ID)
	if err != nil {
		return nil, err
	}
	tasksByCycle := make(map[string][]dcycle.Task, len(cycles))
	done := map[string]bool{}
	for i, c := range cycles {
		tasks, err := s.readableTasks(ctx, &cycles[i])
		if err != nil {
			return nil, err
		}
		tasksByCycle[c.ID] = tasks
		d, _, err := s.outcomes(ctx, idn.TenantID, board, tasks)
		if err != nil {
			return nil, err
		}
		for k, v := range d {
			done[k] = v
		}
	}
	v := dcycle.ComputeVelocity(board.ID, cycles, tasksByCycle, done)
	return &v, nil
}

// outcomes maps task id -> done (category done) and closed (done or
// cancelled), using the board's published workflow.
func (s *Service) outcomes(ctx context.Context, tenantID string, board *dboard.BoardDefinition, tasks []dcycle.Task) (done, closed map[string]bool, err error) {
	done = make(map[string]bool, len(tasks))
	closed = make(map[string]bool, len(tasks))
	if len(tasks) == 0 {
		return done, closed, nil
	}
	def, err := s.workflows.GetPublished(ctx, tenantID, board.WorkflowKey)
	if err != nil {
		return nil, nil, err
	}
	states := make(map[string]dworkflow.State, len(def.Document.States))
	for _, st := range def.Document.States {
		states[st.Key] = st
	}
	for _, task := range tasks {
		st, ok := states[task.StateKey]
		if !ok {
			continue // unknown state: leave the card open
		}
		isDone := st.Category == dworkflow.CategoryDone ||
			(st.IsTerminal && st.Category != dworkflow.CategoryCancelled)
		isClosed := isDone || st.Category == dworkflow.CategoryCancelled
		done[task.ID] = isDone
		closed[task.ID] = isClosed
	}
	return done, closed, nil
}
