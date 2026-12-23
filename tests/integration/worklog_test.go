package integration

import (
	"context"
	"testing"
	"time"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
)

func TestTaskWorklogRepositoryAndRollup(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewTaskRepo(store)
	parent, child := id.NewID(), id.NewID()
	board := "e0000000-0000-4000-8000-000000000001"
	insert := func(taskID, parentID string) {
		mustExec(ctx, t, store, `
			WITH n AS (
				INSERT INTO workspace_sequences (workspace_id, next_number) VALUES ($3::uuid, 2)
				ON CONFLICT (workspace_id) DO UPDATE SET next_number = workspace_sequences.next_number + 1
				RETURNING next_number - 1 AS number
			)
			INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id, parent_id)
			SELECT $1::uuid,$2::uuid,$3::uuid,n.number,'task','Worklog fixture','software_dev',1,'backlog','test',$4::uuid,NULLIF($5,'')::uuid FROM n`,
			taskID, seedTenantID, seedWorkspaceID, board, parentID)
	}
	insert(parent, "")
	insert(child, parent)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM tasks WHERE id = ANY($1::uuid[])`, []string{child, parent})
	})

	now := time.Now().UTC()
	first := &dtask.Worklog{
		ID: id.NewID(), TenantID: seedTenantID, TaskID: child, AuthorID: "u1",
		WorkDate: "2026-01-02", Minutes: 30, Note: "first", CreatedAt: now, UpdatedAt: now,
	}
	if err := repo.CreateWorklog(ctx, first); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := repo.CreateWorklog(ctx, &dtask.Worklog{
		ID: id.NewID(), TenantID: seedTenantID, TaskID: child, AuthorID: "u2",
		WorkDate: "2026-01-01", Minutes: 45, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create second: %v", err)
	}
	if err := repo.CreateWorklog(ctx, &dtask.Worklog{
		ID: id.NewID(), TenantID: seedTenantID, TaskID: parent, AuthorID: "u1",
		WorkDate: "2026-01-01", Minutes: 15, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create parent: %v", err)
	}

	entries, err := repo.ListWorklogs(ctx, seedTenantID, child, dtask.WorklogFilter{})
	if err != nil || len(entries) != 2 || entries[0].WorkDate != "2026-01-02" {
		t.Fatalf("list = %+v, %v", entries, err)
	}
	from := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	byDate, err := repo.ListWorklogs(ctx, seedTenantID, child, dtask.WorklogFilter{From: &from})
	if err != nil || len(byDate) != 1 || byDate[0].ID != first.ID {
		t.Fatalf("date filter = %+v, %v", byDate, err)
	}

	first.Minutes = 60
	first.Note = "edited"
	if err := repo.UpdateWorklog(ctx, first); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, err := repo.GetWorklog(ctx, seedTenantID, child, first.ID)
	if err != nil || got.Minutes != 60 || got.Note != "edited" {
		t.Fatalf("get = %+v, %v", got, err)
	}

	rollup, err := repo.WorklogRollup(ctx, seedTenantID, seedWorkspaceID, board, nil, nil)
	if err != nil {
		t.Fatalf("rollup: %v", err)
	}
	if rollup.TotalMinutes < 120 {
		t.Errorf("rollup total = %d, want at least 120", rollup.TotalMinutes)
	}
	foundParent := false
	for _, bucket := range rollup.ByParent {
		if bucket.ID == parent {
			foundParent = true
		}
	}
	if !foundParent {
		t.Errorf("rollup parents = %+v, want the parent card", rollup.ByParent)
	}

	if err := repo.DeleteWorklog(ctx, seedTenantID, child, first.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repo.GetWorklog(ctx, seedTenantID, child, first.ID); err == nil {
		t.Error("deleted worklog is still readable")
	}
}
