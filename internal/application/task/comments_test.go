package task_test

import (
	"context"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dtask "github.com/kanbanos/platform/internal/domain/task"
)

func seedTask(f *taskFixture) {
	f.repo.created = []*dtask.Task{{ID: "task-1", TenantID: "t1", WorkspaceID: "w1", TypeKey: "task", StateKey: "backlog"}}
}

func TestThreadCommentsNestsRepliesAtAnyDepth(t *testing.T) {
	parent := "root"
	child := "c1"
	flat := []dtask.Comment{
		{ID: "root", Body: "root"},
		{ID: "c1", ParentID: &parent, Body: "reply"},
		{ID: "c2", ParentID: &child, Body: "nested reply"},
		{ID: "orphan", ParentID: strPtr("missing"), Body: "orphan"},
	}
	threads := apptask.ThreadComments(flat)

	if len(threads) != 2 {
		t.Fatalf("expected 2 top-level threads (root + promoted orphan), got %d", len(threads))
	}
	if threads[0].ID != "root" || threads[1].ID != "orphan" {
		t.Fatalf("unexpected top-level order: %s, %s", threads[0].ID, threads[1].ID)
	}
	if len(threads[0].Replies) != 1 || threads[0].Replies[0].ID != "c1" {
		t.Fatalf("reply not nested under parent: %+v", threads[0].Replies)
	}
	if len(threads[0].Replies[0].Replies) != 1 || threads[0].Replies[0].Replies[0].ID != "c2" {
		t.Fatalf("nested reply not preserved: %+v", threads[0].Replies[0].Replies)
	}
	if threads[0].ReplyCount != 1 {
		t.Errorf("reply count = %d, want 1 direct reply", threads[0].ReplyCount)
	}
}

func strPtr(s string) *string { return &s }

func TestAddCommentReplyAndThreadedList(t *testing.T) {
	f := newTaskFixture()
	seedTask(f)
	ctx := identityCtx()

	parent, err := f.svc.AddComment(ctx, "t1", "task-1", apptask.CommentInput{Body: "first"})
	if err != nil {
		t.Fatalf("add parent comment: %v", err)
	}
	reply, err := f.svc.AddComment(ctx, "t1", "task-1", apptask.CommentInput{Body: "second", ParentCommentID: parent.ID})
	if err != nil {
		t.Fatalf("add reply: %v", err)
	}
	if reply.ParentID == nil || *reply.ParentID != parent.ID {
		t.Fatalf("reply parent = %v, want %s", reply.ParentID, parent.ID)
	}
	if len(f.events.published) != 2 || f.events.published[1].Type != devent.TypeCommentCreated {
		t.Fatalf("expected two comment.created events, got %+v", f.events.published)
	}

	threads, err := f.svc.ListComments(ctx, "t1", "task-1")
	if err != nil {
		t.Fatalf("list comments: %v", err)
	}
	if len(threads) != 1 {
		t.Fatalf("expected one thread, got %d", len(threads))
	}
	if len(threads[0].Replies) != 1 || threads[0].Replies[0].ID != reply.ID {
		t.Fatalf("reply not nested: %+v", threads[0].Replies)
	}
}

func TestAddCommentReplyRejectsUnknownParent(t *testing.T) {
	f := newTaskFixture()
	seedTask(f)
	_, err := f.svc.AddComment(identityCtx(), "t1", "task-1", apptask.CommentInput{Body: "x", ParentCommentID: "nope"})
	if err == nil {
		t.Fatal("expected an error for an unknown parent comment")
	}
}

func TestResolveAndUnresolveComment(t *testing.T) {
	f := newTaskFixture()
	seedTask(f)
	ctx := identityCtx()

	c, err := f.svc.AddComment(ctx, "t1", "task-1", apptask.CommentInput{Body: "needs decision"})
	if err != nil {
		t.Fatalf("add comment: %v", err)
	}
	resolved, err := f.svc.ResolveComment(ctx, "t1", "task-1", c.ID, "decided")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.ResolvedAt == nil || resolved.ResolvedBy != "u1" || resolved.ResolutionNote != "decided" {
		t.Fatalf("resolution not recorded: %+v", resolved)
	}
	if len(f.events.published) != 2 || f.events.published[1].Type != devent.TypeCommentResolved {
		t.Fatalf("expected comment.resolved event, got %+v", f.events.published)
	}

	task, err := f.svc.Get(ctx, "t1", "task-1")
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if task.CommentStats == nil || task.CommentStats.Total != 1 || task.CommentStats.Resolved != 1 || task.CommentStats.Unresolved != 0 {
		t.Fatalf("unexpected comment stats: %+v", task.CommentStats)
	}

	reopened, err := f.svc.UnresolveComment(ctx, "t1", "task-1", c.ID)
	if err != nil {
		t.Fatalf("unresolve: %v", err)
	}
	if reopened.ResolvedAt != nil || reopened.ResolvedBy != "" {
		t.Fatalf("comment should be reopened: %+v", reopened)
	}
	if f.events.published[len(f.events.published)-1].Type != devent.TypeCommentUnresolved {
		t.Fatalf("expected comment.unresolved event")
	}

	task, err = f.svc.Get(context.Background(), "t1", "task-1")
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if task.CommentStats.Unresolved != 1 {
		t.Fatalf("unresolved count = %d, want 1", task.CommentStats.Unresolved)
	}
}
