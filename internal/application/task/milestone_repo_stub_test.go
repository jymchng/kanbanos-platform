package task_test

import (
	"context"

	dtask "github.com/kanbanos/platform/internal/domain/task"
)

// The cancellation tests use their own repository fake; milestones are not
// part of those scenarios, so they are stubbed here.
func (r *cancelRepo) CreateMilestone(context.Context, *dtask.Milestone) error { return nil }
func (r *cancelRepo) GetMilestone(context.Context, string, string) (*dtask.Milestone, error) {
	return nil, nil
}
func (r *cancelRepo) ListMilestones(context.Context, string, string) ([]dtask.Milestone, error) {
	return nil, nil
}
func (r *cancelRepo) UpdateMilestone(context.Context, *dtask.Milestone) error { return nil }
func (r *cancelRepo) DeleteMilestone(context.Context, string, string) error   { return nil }
func (r *cancelRepo) AssignMilestone(context.Context, string, string, string) error {
	return nil
}
func (r *cancelRepo) UnassignMilestone(context.Context, string, string, string) error {
	return nil
}
func (r *cancelRepo) MilestoneTasks(context.Context, string, string) ([]dtask.Task, error) {
	return nil, nil
}
func (r *cancelRepo) MilestoneClosedTaskIDs(context.Context, string, string) ([]string, error) {
	return nil, nil
}
