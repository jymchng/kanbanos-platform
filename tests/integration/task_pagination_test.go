package integration

import (
	"context"
	"fmt"
	"testing"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// TestTaskKeysetPaginationStableUnderInserts pages a task list while newer
// tasks are inserted between pages. Keyset paging must return every existing
// task exactly once, in descending number order, and never leak a newer insert
// into a later page (offset paging would shift rows and duplicate or skip).
func TestTaskKeysetPaginationStableUnderInserts(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewTaskRepo(store)

	tenantID, workspaceID := id.NewID(), id.NewID()
	mustExec(ctx, t, store, `INSERT INTO tenants (id, name, slug) VALUES ($1, 'keyset', $2)`, tenantID, "keyset-"+tenantID)
	mustExec(ctx, t, store, `INSERT INTO workspaces (id, tenant_id, name, slug) VALUES ($1, $2, 'w', 'w')`, workspaceID, tenantID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tenantID)
	})
	insertTask := func(number int64) {
		mustExec(ctx, t, store, `
			INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id)
			VALUES ($1, $2, $3, $4, 'task', $5, 'default', 1, 'todo', 'test')`,
			id.NewID(), tenantID, workspaceID, number, fmt.Sprintf("Task %d", number))
	}
	const seeded = 120
	for n := int64(1); n <= seeded; n++ {
		insertTask(n)
	}

	seen := map[int64]bool{}
	var previous int64 = 1 << 62
	req := pagination.NumberCursorRequest{Limit: 10}
	for page := 1; ; page++ {
		if page > seeded {
			t.Fatal("pagination did not terminate")
		}
		result, total, err := repo.ListCursor(ctx, tenantID, dtask.Filter{WorkspaceID: workspaceID}, req)
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if total < seeded {
			t.Fatalf("page %d total = %d, want at least %d", page, total, seeded)
		}
		for _, task := range result.Items {
			if seen[task.Number] {
				t.Fatalf("task %d returned twice", task.Number)
			}
			if task.Number >= previous {
				t.Fatalf("page %d out of order: %d after %d", page, task.Number, previous)
			}
			if task.Number > seeded {
				t.Fatalf("page %d leaked a concurrently inserted task %d", page, task.Number)
			}
			previous = task.Number
			seen[task.Number] = true
		}
		if !result.HasMore {
			break
		}
		cursor, err := pagination.DecodeNumberCursor(result.NextCursor)
		if err != nil || cursor == nil {
			t.Fatalf("page %d next cursor = %q: %v", page, result.NextCursor, err)
		}
		req.Cursor = cursor
		insertTask(int64(1000 + page))
	}
	if len(seen) != seeded {
		t.Fatalf("saw %d tasks, want %d", len(seen), seeded)
	}
}
