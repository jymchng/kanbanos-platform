package task_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// assignOnly grants "member" the assign permission and nothing else to anyone.
type assignOnly struct{}

func (assignOnly) Authorize(ctx context.Context, action, _ string, _ dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: action == dpolicy.ActionAssign && appctx.ActorID(ctx) == "member"}
}

func TestAssignUser(t *testing.T) {
	f := newRuleFixture("backlog")
	events := &fakeEvents{}
	svc := apptask.NewService(f.repo, f.wf, &fakeTaskTypes{}, assignOnly{}, events, &passthroughTx{}, nil)

	if err := svc.AssignUser(as("viewer"), "t1", "task-1", "new"); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("without the assign permission: %v, want forbidden", err)
	}
	for range 2 { // the second call finds the person assigned
		if err := svc.AssignUser(as("member"), "t1", "task-1", "new"); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.repo.task.AssigneeIDs; !slices.Equal(got, []string{"assignee", "new"}) || f.repo.task.Version != 2 {
		t.Errorf("assignees = %v at version %d, want the new person added once", got, f.repo.task.Version)
	}
	if len(events.published) != 2 || events.published[0].Type != devent.TypeTaskUpdated || events.published[1].Type != devent.TypeTaskAssigned {
		t.Fatalf("events = %+v, want task.updated and task.assigned", events.published)
	}
	var payload struct {
		AssigneeIDs []string `json:"assignee_ids"`
	}
	_ = json.Unmarshal(events.published[1].Payload, &payload)
	if events.published[1].ActorID != "member" || !slices.Equal(payload.AssigneeIDs, []string{"new"}) {
		t.Errorf("task.assigned by %q for %v, want only the new person notified", events.published[1].ActorID, payload.AssigneeIDs)
	}
}

func (assignOnly) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}
