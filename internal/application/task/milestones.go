package task

import (
	"context"
	"strings"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/shared/clock"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// MilestoneInput creates or edits a milestone/release (card #165).
type MilestoneInput struct {
	WorkspaceID string     `json:"workspace_id"`
	Name        string     `json:"name"`
	Version     string     `json:"version"`
	Description string     `json:"description"`
	DueDate     *time.Time `json:"due_date"`
	// Closed is tri-state: nil leaves the state alone, true closes the
	// milestone, false reopens it.
	Closed *bool `json:"closed"`
}

func (s *Service) ListMilestones(ctx context.Context, tenantID, workspaceID string) ([]dtask.Milestone, error) {
	if err := apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionView, "milestone", tenantID); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("workspace_id", workspaceID, 64); err != nil {
		return nil, err
	}
	list, err := s.repo.ListMilestones(ctx, tenantID, workspaceID)
	if err != nil {
		return nil, err
	}
	now := clock.Now()
	for i := range list {
		list[i].ComputeOverdue(now)
	}
	return list, nil
}

func (s *Service) GetMilestone(ctx context.Context, tenantID, milestoneID string) (*dtask.Milestone, error) {
	if err := apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionView, "milestone", tenantID); err != nil {
		return nil, err
	}
	m, err := s.repo.GetMilestone(ctx, tenantID, milestoneID)
	if err != nil {
		return nil, err
	}
	m.ComputeOverdue(clock.Now())
	return m, nil
}

func (s *Service) CreateMilestone(ctx context.Context, tenantID string, in MilestoneInput) (*dtask.Milestone, error) {
	if err := apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionConfigure, "milestone", tenantID); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, apperrors.Validation("name is required")
	}
	if strings.TrimSpace(in.WorkspaceID) == "" {
		return nil, apperrors.Validation("workspace_id is required")
	}
	now := clock.Now()
	m := &dtask.Milestone{
		ID:          id.NewID(),
		TenantID:    tenantID,
		WorkspaceID: strings.TrimSpace(in.WorkspaceID),
		Name:        name,
		Version:     strings.TrimSpace(in.Version),
		Description: strings.TrimSpace(in.Description),
		DueDate:     in.DueDate,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if in.Closed != nil && *in.Closed {
		m.ClosedAt = &now
	}
	if err := s.repo.CreateMilestone(ctx, m); err != nil {
		return nil, err
	}
	return s.GetMilestone(ctx, tenantID, m.ID)
}

func (s *Service) UpdateMilestone(ctx context.Context, tenantID, milestoneID string, in MilestoneInput) (*dtask.Milestone, error) {
	if err := apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionConfigure, "milestone", tenantID); err != nil {
		return nil, err
	}
	m, err := s.repo.GetMilestone(ctx, tenantID, milestoneID)
	if err != nil {
		return nil, err
	}
	if name := strings.TrimSpace(in.Name); name != "" {
		m.Name = name
	}
	m.Version = strings.TrimSpace(in.Version)
	m.Description = strings.TrimSpace(in.Description)
	m.DueDate = in.DueDate
	if in.Closed != nil {
		if *in.Closed && m.ClosedAt == nil {
			closed := clock.Now()
			m.ClosedAt = &closed
		} else if !*in.Closed {
			m.ClosedAt = nil
		}
	}
	m.UpdatedAt = clock.Now()
	if err := s.repo.UpdateMilestone(ctx, m); err != nil {
		return nil, err
	}
	return s.GetMilestone(ctx, tenantID, milestoneID)
}

func (s *Service) DeleteMilestone(ctx context.Context, tenantID, milestoneID string) error {
	if err := apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionConfigure, "milestone", tenantID); err != nil {
		return err
	}
	return s.repo.DeleteMilestone(ctx, tenantID, milestoneID)
}

func (s *Service) AssignTaskToMilestone(ctx context.Context, tenantID, milestoneID, taskID string) (*dtask.Task, error) {
	if err := apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionAssign, "milestone", tenantID); err != nil {
		return nil, err
	}
	m, err := s.repo.GetMilestone(ctx, tenantID, milestoneID)
	if err != nil {
		return nil, err
	}
	t, err := s.repo.Get(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if t.WorkspaceID != m.WorkspaceID {
		return nil, apperrors.Validation("task and milestone belong to different workspaces")
	}
	if err := s.repo.AssignMilestone(ctx, tenantID, milestoneID, taskID); err != nil {
		return nil, err
	}
	return s.repo.Get(ctx, tenantID, taskID)
}

// UnassignTaskFromMilestone removes a card from the named milestone. A card
// that is not in it is not found, and keeps the milestone it has.
func (s *Service) UnassignTaskFromMilestone(ctx context.Context, tenantID, milestoneID, taskID string) (*dtask.Task, error) {
	if err := apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionAssign, "milestone", tenantID); err != nil {
		return nil, err
	}
	if err := s.repo.UnassignMilestone(ctx, tenantID, milestoneID, taskID); err != nil {
		return nil, err
	}
	return s.repo.Get(ctx, tenantID, taskID)
}

// MilestoneReleaseNotes groups a milestone's cards into closed and open.
func (s *Service) MilestoneReleaseNotes(ctx context.Context, tenantID, milestoneID string) (*dtask.ReleaseNotes, error) {
	m, err := s.GetMilestone(ctx, tenantID, milestoneID)
	if err != nil {
		return nil, err
	}
	tasks, err := s.repo.MilestoneTasks(ctx, tenantID, milestoneID)
	if err != nil {
		return nil, err
	}
	closedIDs, err := s.repo.MilestoneClosedTaskIDs(ctx, tenantID, milestoneID)
	if err != nil {
		return nil, err
	}
	closed := make(map[string]bool, len(closedIDs))
	for _, taskID := range closedIDs {
		closed[taskID] = true
	}
	notes := &dtask.ReleaseNotes{Milestone: *m, Closed: []dtask.Task{}, Open: []dtask.Task{}}
	for _, task := range tasks {
		if closed[task.ID] {
			notes.Closed = append(notes.Closed, task)
		} else {
			notes.Open = append(notes.Open, task)
		}
	}
	return notes, nil
}
