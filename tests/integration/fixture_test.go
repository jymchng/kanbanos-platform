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
			SELECT $1::uuid,$2::uuid,$3::uuid,n.number,'task',$4,'software_dev',1,'backlog','test',$5::uuid FROM n`,
			taskID, seedTenantID, seedWorkspaceID, fmt.Sprintf("Fixture task %d", i), boardID); err != nil {
			tb.Fatalf("create fixture task %d: %v", i, err)
		}
		taskIDs = append(taskIDs, taskID)
	}

	tb.Cleanup(func() {
		clean := context.Background()
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`DELETE FROM workflow_transition_history WHERE task_id = ANY($1::uuid[])`, []any{taskIDs}},
			{`DELETE FROM domain_events WHERE aggregate_id = ANY($1::text[])`, []any{taskIDs}},
			{`DELETE FROM tasks WHERE id = ANY($1::uuid[])`, []any{taskIDs}},
			{`DELETE FROM board_definitions WHERE id = $1::uuid`, []any{boardID}},
		} {
			if _, err := store.Exec(clean, q.sql, q.args...); err != nil {
				tb.Errorf("clean up fixture: %v", err)
			}
		}
	})
	return boardID, taskIDs
}
