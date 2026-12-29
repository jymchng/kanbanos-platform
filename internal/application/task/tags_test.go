package task_test

import (
	"context"
	"slices"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// editOnly grants "member" the edit permission and nothing else to anyone.
type editOnly struct{}

func (editOnly) Authorize(ctx context.Context, action, _ string, _ dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: action == dpolicy.ActionEdit && appctx.ActorID(ctx) == "member"}
}
func (editOnly) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}

func TestAddAndRemoveATag(t *testing.T) {
	f, events := newRuleFixture("backlog"), &fakeEvents{}
	f.repo.task.Tags = []string{"typed"}
	svc := apptask.NewService(f.repo, f.wf, &fakeTaskTypes{}, editOnly{}, events, &passthroughTx{}, nil)
	version := f.repo.task.Version

	if err := svc.AddTag(as("viewer"), "t1", "task-1", "go"); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Errorf("add without the edit permission: %v, want forbidden", err)
	}
	if _, err := svc.RemoveTag(as("viewer"), "t1", "task-1", "typed"); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Errorf("remove without the edit permission: %v, want forbidden", err)
	}
	if err := svc.AddTag(context.Background(), "t1", "task-1", "go"); err == nil {
		t.Error("add without a caller worked")
	}
	for range 2 { // the second call changes nothing
		if err := svc.AddTag(as("member"), "t1", "task-1", "go"); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.repo.task; !slices.Equal(got.Tags, []string{"typed", "go"}) || got.Version != version+1 {
		t.Errorf("tags = %v at version %d, want go added once", got.Tags, got.Version)
	}
	for i, want := range []bool{true, false} {
		if removed, err := svc.RemoveTag(as("member"), "t1", "task-1", "typed"); err != nil || removed != want {
			t.Errorf("remove %d = %v, %v, want %v", i+1, removed, err, want)
		}
	}
	if got := f.repo.task; !slices.Equal(got.Tags, []string{"go"}) || got.Version != version+2 {
		t.Errorf("tags = %v at version %d, want typed removed once", got.Tags, got.Version)
	}
	if len(events.published) != 2 || events.published[0].Type != devent.TypeTaskUpdated || events.published[0].ActorID != "member" {
		t.Errorf("events = %+v, want task.updated for each change", events.published)
	}
}
