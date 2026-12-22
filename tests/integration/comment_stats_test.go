package integration

import (
	"context"
	"testing"
	"time"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// TestTaskListCommentStatsBatchedAndCached checks that one list page costs one
// comment aggregate for the whole page (not one per task), that a repeat read
// is served from the cache, and that adding a comment invalidates just that
// task. It also pins the resolved/unresolved/replies totals.
func TestTaskListCommentStatsBatchedAndCached(t *testing.T) {
	counter := &statementCounter{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(counter))
	repo := postgres.NewTaskRepo(store)
	boardID := "e0000000-0000-4000-8000-000000000001"
	board := &boardID

	taskA, taskB := id.NewID(), id.NewID()
	insertTask := func(taskID, title string) {
		mustExec(ctx, t, store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id)
			SELECT $1,$2,$3, COALESCE(max(number),0)+1,'task',$4,'software_dev',1,'backlog','comment-stats',$5 FROM tasks WHERE workspace_id=$3`,
			taskID, seedTenantID, seedWorkspaceID, title, boardID)
	}
	insertTask(taskA, "Comment stats A")
	insertTask(taskB, "Comment stats B")
	t.Cleanup(func() {
		clean := context.Background()
		if _, err := store.Exec(clean, `DELETE FROM tasks WHERE id = ANY($1::uuid[])`, []string{taskA, taskB}); err != nil {
			t.Errorf("clean up tasks: %v", err)
		}
	})

	at := time.Now().UTC()
	comment := func(taskID string, parent *string, resolved bool) string {
		commentID := id.NewID()
		var resolvedAt *time.Time
		resolvedBy := ""
		if resolved {
			resolvedAt = &at
			resolvedBy = seedHumanID
		}
		mustExec(ctx, t, store, `INSERT INTO task_comments (id, tenant_id, task_id, parent_id, author_id, author_type, body, resolved_at, resolved_by, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,'human','stats',$6,$7,$8,$8)`,
			commentID, seedTenantID, taskID, parent, seedHumanID, resolvedAt, resolvedBy, at)
		return commentID
	}
	// A: one resolved root, one unresolved root, one unresolved reply.
	aRoot := comment(taskA, nil, true)
	comment(taskA, nil, false)
	comment(taskA, &aRoot, false)
	// B: one resolved root and one unresolved reply.
	bRoot := comment(taskB, nil, true)
	comment(taskB, &bRoot, false)

	page := pagination.PageRequest{Limit: 1000}
	list := func() map[string]dtask.Task {
		t.Helper()
		items, _, err := repo.List(ctx, seedTenantID, dtask.Filter{BoardID: board}, page)
		if err != nil {
			t.Fatalf("list tasks: %v", err)
		}
		byID := make(map[string]dtask.Task, len(items))
		for _, item := range items {
			byID[item.ID] = item
		}
		return byID
	}

	// First read: exactly one aggregate for the whole page.
	counter.reset()
	byID := list()
	if n := countStatements(counter.snapshot(), "GROUP BY task_id"); n != 1 {
		t.Errorf("%d comment aggregate queries for one page, want 1", n)
	}
	wantA := dtask.CommentStats{Total: 3, Resolved: 1, Unresolved: 2, Replies: 1}
	if got := byID[taskA].CommentStats; got == nil || *got != wantA {
		t.Errorf("task A stats = %+v, want %+v", got, wantA)
	}
	wantB := dtask.CommentStats{Total: 2, Resolved: 1, Unresolved: 1, Replies: 1}
	if got := byID[taskB].CommentStats; got == nil || *got != wantB {
		t.Errorf("task B stats = %+v, want %+v", got, wantB)
	}

	// Second read: served from the cache, no aggregate at all.
	counter.reset()
	list()
	if n := countStatements(counter.snapshot(), "GROUP BY task_id"); n != 0 {
		t.Errorf("%d comment aggregate queries on a cached page, want 0", n)
	}

	// A new comment invalidates only its task, so the next page re-aggregates
	// once and reports the new total.
	if err := repo.AddComment(ctx, &dtask.Comment{
		ID: id.NewID(), TenantID: seedTenantID, TaskID: taskA, AuthorID: seedHumanID,
		AuthorType: "human", Body: "one more", CreatedAt: at, UpdatedAt: at,
	}); err != nil {
		t.Fatalf("add comment: %v", err)
	}
	counter.reset()
	byID = list()
	if n := countStatements(counter.snapshot(), "GROUP BY task_id"); n != 1 {
		t.Errorf("%d comment aggregate queries after invalidation, want 1", n)
	}
	if got := byID[taskA].CommentStats; got == nil || got.Total != wantA.Total+1 || got.Unresolved != wantA.Unresolved+1 {
		t.Errorf("task A stats after comment = %+v, want total %d unresolved %d", got, wantA.Total+1, wantA.Unresolved+1)
	}
}
