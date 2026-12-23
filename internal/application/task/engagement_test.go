package task_test

import (
	"context"
	"testing"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
)

func engagementCtx() context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "u1", TenantID: "t1", Type: appctx.ActorHuman,
	})
}

func TestWatchAndVoteEngagement(t *testing.T) {
	f := newTaskFixture()
	f.repo.created = []*dtask.Task{{ID: "task-1", TenantID: "t1", Number: 1, Title: "Card"}}

	watched, err := f.svc.Watch(engagementCtx(), "t1", "task-1")
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	if !watched.Watching {
		t.Errorf("watch = %+v, want Watching", watched)
	}

	voted, err := f.svc.Vote(engagementCtx(), "t1", "task-1")
	if err != nil {
		t.Fatalf("vote: %v", err)
	}
	if !voted.Voted || voted.VoteCount != 1 {
		t.Errorf("vote = %+v, want voted with count 1", voted)
	}

	unvoted, err := f.svc.Unvote(engagementCtx(), "t1", "task-1")
	if err != nil {
		t.Fatalf("unvote: %v", err)
	}
	if unvoted.Voted || unvoted.VoteCount != 0 {
		t.Errorf("unvote = %+v, want cleared", unvoted)
	}

	unwatched, err := f.svc.Unwatch(engagementCtx(), "t1", "task-1")
	if err != nil {
		t.Fatalf("unwatch: %v", err)
	}
	if unwatched.Watching {
		t.Errorf("unwatch = %+v, want not watching", unwatched)
	}

	got, err := f.svc.GetEngagement(engagementCtx(), "t1", "task-1")
	if err != nil || got == nil {
		t.Fatalf("get engagement: %+v %v", got, err)
	}
}
