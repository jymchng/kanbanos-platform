package integration

import (
	"context"
	"fmt"
	"testing"

	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
)

// fixtureBoard creates an isolated board with n tasks in the seeded tenant and
// workspace, and deletes them again when the test ends (t.Cleanup). Tests that
// used to lean on the demo cards can run unchanged on a fresh migrated
// database, where 000018_remove_placeholder_tasks leaves no tasks behind.
//
// It returns the board id and the ids of the created tasks, in creation order.
func fixtureBoard(tb testing.TB, ctx context.Context, store *postgres.Store, n int) (boardID string, taskIDs []string) {
	tb.Helper()
	boardID = id.NewID()
	if _, err := store.Exec(ctx, `
		INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
		VALUES ($1::uuid,$2,$3,$4,'Fixture board','software_dev','test')`,
		boardID, seedTenantID, seedWorkspaceID, "fixture-"+boardID); err != nil {
		tb.Fatalf("create fixture board: %v", err)
	}

	// Register cleanup as soon as the board exists. taskIDs is filled below,
	// and the closure reads it when the test ends, so a failure mid-loop still
	// removes the board and every task created so far.
	tb.Cleanup(func() {
		clean := context.Background()
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`DELETE FROM workflow_instances WHERE task_id = ANY($1::uuid[])`, []any{taskIDs}},
			{`DELETE FROM workflow_transition_history WHERE task_id = ANY($1::uuid[])`, []any{taskIDs}},
			{`DELETE FROM domain_events WHERE aggregate_id = ANY($1::text[])`, []any{taskIDs}},
			{`DELETE FROM audit_events WHERE resource_type = 'task' AND resource_id = ANY($1::text[])`, []any{taskIDs}},
			{`DELETE FROM notifications WHERE resource_type = 'task' AND resource_id = ANY($1::text[])`, []any{taskIDs}},
			{`DELETE FROM tasks WHERE id = ANY($1::uuid[])`, []any{taskIDs}},
			{`DELETE FROM board_definitions WHERE id = $1::uuid`, []any{boardID}},
		} {
			if _, err := store.Exec(clean, q.sql, q.args...); err != nil {
				tb.Errorf("clean up fixture: %v", err)
			}
		}
	})

	for i := range n {
		taskID := id.NewID()
		// Take the task number from the workspace sequence, exactly like the
		// task repository does, so a fixture task can never collide with a
		// task created through the service while it exists.
		if _, err := store.Exec(ctx, `
			WITH n AS (
				INSERT INTO workspace_sequences (workspace_id, next_number) VALUES ($3::uuid, 2)
				ON CONFLICT (workspace_id) DO UPDATE SET next_number = workspace_sequences.next_number + 1
				RETURNING next_number - 1 AS number
			)
			INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id)
			SELECT $1::uuid,$2::uuid,$3::uuid,n.number,'task',$4,'software_dev',1,'backlog',$6,$5::uuid FROM n`,
			taskID, seedTenantID, seedWorkspaceID, fmt.Sprintf("Fixture task %d", i), boardID, seedHumanID); err != nil {
			tb.Fatalf("create fixture task %d: %v", i, err)
		}
		taskIDs = append(taskIDs, taskID)
	}

	return boardID, taskIDs
}

// cleanupTask registers a t.Cleanup that removes every row a fixture task can
// leave behind. FK children (comments, attachments, relationships, reviews,
// handoffs, filed cards) cascade with the task; workflow, event, audit and
// notification rows keep a plain task/resource id and must be deleted first.
func cleanupTask(tb testing.TB, ctx context.Context, store *postgres.Store, taskID string) {
	tb.Helper()
	tb.Cleanup(func() {
		clean := context.Background()
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`DELETE FROM workflow_instances WHERE task_id=$1::uuid`, []any{taskID}},
			{`DELETE FROM workflow_transition_history WHERE task_id=$1::uuid`, []any{taskID}},
			{`DELETE FROM domain_events WHERE aggregate_id=$1`, []any{taskID}},
			{`DELETE FROM audit_events WHERE resource_type='task' AND resource_id=$1`, []any{taskID}},
			{`DELETE FROM notifications WHERE resource_type='task' AND resource_id=$1`, []any{taskID}},
			{`DELETE FROM tasks WHERE id=$1::uuid`, []any{taskID}},
		} {
			if _, err := store.Exec(clean, q.sql, q.args...); err != nil {
				tb.Errorf("clean up task %s: %v", taskID, err)
			}
		}
	})
}

// TestFixtureBoardCleanup checks the fixture metadata and that its t.Cleanup
// removes the board, its tasks and task-linked rows that do not cascade.
func TestFixtureBoardCleanup(t *testing.T) {
	ctx, store := requireDatabase(t)

	var boardID string
	var taskIDs []string
	t.Run("populate", func(t *testing.T) {
		boardID, taskIDs = fixtureBoard(t, ctx, store, 2)
		if len(taskIDs) != 2 {
			t.Fatalf("fixture task ids = %d, want 2", len(taskIDs))
		}
		if got := scalar[string](ctx, t, store, `SELECT creator_id FROM tasks WHERE id = $1`, taskIDs[0]); got != seedHumanID {
			t.Errorf("fixture task creator_id = %q, want %q", got, seedHumanID)
		}

		taskID := taskIDs[0]
		mustExec(ctx, t, store, `INSERT INTO workflow_instances
			(id, tenant_id, workflow_key, workflow_version, task_id, current_state)
			VALUES ($1, $2, 'software_dev', 1, $3, 'backlog')`, id.NewID(), seedTenantID, taskID)
		mustExec(ctx, t, store, `INSERT INTO workflow_transition_history
			(id, tenant_id, task_id, workflow_key, workflow_version, from_state, to_state, actor_type, actor_id)
			VALUES ($1, $2, $3, 'software_dev', 1, 'backlog', 'review', 'human', $4)`,
			id.NewID(), seedTenantID, taskID, seedHumanID)
		mustExec(ctx, t, store, `INSERT INTO domain_events
			(id, tenant_id, type, aggregate_type, aggregate_id, occurred_at, published_at)
			VALUES ($1, $2, 'task.updated', 'task', $3, now(), now())`, id.NewID(), seedTenantID, taskID)
		mustExec(ctx, t, store, `INSERT INTO audit_events
			(id, tenant_id, actor_type, actor_id, action, resource_type, resource_id)
			VALUES ($1, $2, 'human', $3, 'task.updated', 'task', $4)`, id.NewID(), seedTenantID, seedHumanID, taskID)
		mustExec(ctx, t, store, `INSERT INTO notifications
			(id, tenant_id, recipient_id, type, title, resource_type, resource_id)
			VALUES ($1, $2, $3, 'review_requested', 'Fixture notification', 'task', $4)`,
			id.NewID(), seedTenantID, seedHumanID, taskID)
	})

	for _, check := range []struct {
		name string
		sql  string
	}{
		{"board", `SELECT count(*)::int FROM board_definitions WHERE id = $1::uuid`},
		{"tasks", `SELECT count(*)::int FROM tasks WHERE id = ANY($1::uuid[])`},
		{"workflow instances", `SELECT count(*)::int FROM workflow_instances WHERE task_id = ANY($1::uuid[])`},
		{"workflow history", `SELECT count(*)::int FROM workflow_transition_history WHERE task_id = ANY($1::uuid[])`},
		{"domain events", `SELECT count(*)::int FROM domain_events WHERE aggregate_id = ANY($1::text[])`},
		{"audit events", `SELECT count(*)::int FROM audit_events WHERE resource_type = 'task' AND resource_id = ANY($1::text[])`},
		{"notifications", `SELECT count(*)::int FROM notifications WHERE resource_type = 'task' AND resource_id = ANY($1::text[])`},
	} {
		args := []any{taskIDs}
		if check.name == "board" {
			args = []any{boardID}
		}
		if got := scalar[int](ctx, t, store, check.sql, args...); got != 0 {
			t.Errorf("%s rows left after fixture cleanup = %d, want 0", check.name, got)
		}
	}
}
