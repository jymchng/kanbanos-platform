package integration

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// These tests guard migration 000019_board_column_index: board reads fetch one
// board's live cards newest first, and state filters arrive as
// state_key = ANY($n). They need the integration database
// (KANBANOS_INTEGRATION=1 + a migrated Postgres), like the other tests in this
// package.

const (
	boardIndexBoardID     = "e0000000-0000-4000-8000-000000000001"
	boardIndexWorkspaceID = "b0000000-0000-4000-8000-000000000001"
	boardIndexTitlePrefix = "card11-index-test-"
)

// TestBoardColumnIndexExists checks the migrated index definition, including
// the partial predicate and the number DESC ordering column.
func TestBoardColumnIndexExists(t *testing.T) {
	ctx, store := requireDatabase(t)
	definition := scalar[string](ctx, t, store, `
		SELECT indexdef FROM pg_indexes
		WHERE schemaname = current_schema() AND indexname = 'tasks_board_column_idx'`)
	for _, want := range []string{
		"(tenant_id, board_id, number DESC)",
		"WHERE (archived_at IS NULL)",
	} {
		if !strings.Contains(definition, want) {
			t.Errorf("tasks_board_column_idx definition missing %q:\n%s", want, definition)
		}
	}
}

// TestBoardColumnQueryUsesIndexWithoutSort runs the board read shapes under
// EXPLAIN ANALYZE and asserts the planner walks the composite index in number
// order instead of sorting:
//   - the snapshot page (board + workspace, no state filter), and
//   - a column page (board + state_key = ANY), the production filter shape.
func TestBoardColumnQueryUsesIndexWithoutSort(t *testing.T) {
	ctx, store := requireDatabase(t)

	// Enough rows per state for the planner to prefer the ordered index over a
	// sequential scan + sort; archived rows exercise the partial predicate.
	mustExec(ctx, t, store, `
		INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title,
		                   workflow_key, workflow_version, state_key, creator_id,
		                   board_id, archived_at)
		SELECT gen_random_uuid(), $1, $2, 900000000 + g, 'feature', $3 || g,
		       'default', 1,
		       (ARRAY['card11-index-a','card11-index-b','card11-index-c','card11-index-d','card11-index-e'])[1 + (g % 5)],
		       $4, $5, CASE WHEN g % 10 = 0 THEN now() END
		FROM generate_series(1, 3000) g`,
		seedTenantID, boardIndexWorkspaceID, boardIndexTitlePrefix, seedAgentID, boardIndexBoardID)
	t.Cleanup(func() {
		mustExec(ctx, t, store, `DELETE FROM tasks WHERE title LIKE $1`, boardIndexTitlePrefix+"%")
		mustExec(ctx, t, store, `ANALYZE tasks`)
	})
	mustExec(ctx, t, store, `ANALYZE tasks`)

	explain := func(name, query string, requireIndex bool, args ...any) string {
		t.Helper()
		rows, err := store.Query(ctx, `EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF, SUMMARY OFF) `+query, args...)
		if err != nil {
			t.Fatalf("%s: explain: %v", name, err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("%s: read plan: %v", name, err)
		}
		plan := strings.Join(lines, "\n")
		if requireIndex && !strings.Contains(plan, "Index Scan using tasks_board_column_idx") {
			t.Errorf("%s does not use tasks_board_column_idx:\n%s", name, plan)
		}
		if strings.Contains(plan, "Sort") {
			t.Errorf("%s still sorts:\n%s", name, plan)
		}
		return plan
	}

	// The workspace unique index can also satisfy this order, so only the
	// no-sort property is asserted; the ANY shape below has no such alternative.
	explain("board snapshot page", `
		SELECT id FROM tasks
		WHERE tenant_id = $1 AND archived_at IS NULL
		  AND workspace_id = $2 AND board_id = $3
		ORDER BY number DESC LIMIT 1000`, false,
		seedTenantID, boardIndexWorkspaceID, boardIndexBoardID)

	explain("board column page (state_key = ANY)", `
		SELECT id FROM tasks
		WHERE tenant_id = $1 AND archived_at IS NULL
		  AND board_id = $2 AND state_key = ANY($3)
		ORDER BY number DESC LIMIT 10`, true,
		seedTenantID, boardIndexBoardID, []string{"card11-index-a", "card11-index-b"})
}

// TestBoardIncludeCancelledSnapshotPath documents the snapshot's
// include_cancelled shape: buildTaskWhere expands the archive predicate to
// (archived_at IS NULL OR cancelled_at IS NOT NULL), so cancelled archived
// cards stay in the result. The partial board index only covers
// archived_at IS NULL and is therefore not required for this path; the planner
// may use tasks_board_idx or the workspace unique index, but must still avoid a
// Sort for the newest-first page.
func TestBoardIncludeCancelledSnapshotPath(t *testing.T) {
	ctx, store := requireDatabase(t)
	board := id.NewID()
	const prefix = "card11-include-cancelled-"
	mustExec(ctx, t, store, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
		VALUES ($1::uuid,$2::uuid,$3::uuid,$4,'Include cancelled fixture','software_dev','test')`,
		board, seedTenantID, boardIndexWorkspaceID, "include-cancelled-"+board)
	t.Cleanup(func() {
		mustExec(ctx, t, store, `DELETE FROM tasks WHERE board_id=$1::uuid`, board)
		mustExec(ctx, t, store, `DELETE FROM board_definitions WHERE id=$1::uuid`, board)
		mustExec(ctx, t, store, `ANALYZE tasks`)
	})

	// Sentinel rows: 3000 is archived+cancelled and must come back, 2990 is
	// archived only and must not, 2998 is live.
	mustExec(ctx, t, store, `
		INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title,
		                   workflow_key, workflow_version, state_key, creator_id,
		                   board_id, archived_at, cancelled_at)
		SELECT gen_random_uuid(), $1, $2,
		       (SELECT COALESCE(max(number),0) FROM tasks WHERE workspace_id=$2) + g,
		       'feature', $3 || g, 'default', 1, 'done', $4, $5,
		       CASE WHEN g % 10 = 0 OR g = 3000 THEN now() END,
		       CASE WHEN g % 7 = 0 OR g = 3000 THEN now() END
		FROM generate_series(1, 3000) g`,
		seedTenantID, boardIndexWorkspaceID, prefix, seedAgentID, board)
	mustExec(ctx, t, store, `ANALYZE tasks`)

	// Same WHERE/ORDER shape as board.Service.Snapshot with IncludeCancelled.
	rows, err := store.Query(ctx, `
		EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF, SUMMARY OFF)
		SELECT id FROM tasks
		WHERE tenant_id = $1 AND (archived_at IS NULL OR cancelled_at IS NOT NULL)
		  AND workspace_id = $2 AND board_id = $3
		ORDER BY number DESC LIMIT 1000`,
		seedTenantID, boardIndexWorkspaceID, board)
	if err != nil {
		t.Fatalf("explain include_cancelled snapshot: %v", err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("read include_cancelled plan: %v", err)
	}
	plan := strings.Join(lines, "\n")
	if strings.Contains(plan, "Sort") {
		t.Errorf("include_cancelled snapshot still sorts:\n%s", plan)
	}
	t.Logf("include_cancelled plan (the partial board index is optional here):\n%s", plan)

	items, _, err := postgres.NewTaskRepo(store).List(ctx, seedTenantID, dtask.Filter{
		BoardID: &board, WorkspaceID: boardIndexWorkspaceID,
		IncludeCancelledArchived: true,
	}, pagination.PageRequest{Limit: 200})
	if err != nil {
		t.Fatalf("list include_cancelled snapshot: %v", err)
	}
	titles := make(map[string]bool, len(items))
	for _, item := range items {
		titles[item.Title] = true
	}
	if !titles[prefix+"3000"] {
		t.Error("cancelled archived card missing from the include_cancelled snapshot")
	}
	if titles[prefix+"2990"] {
		t.Error("archived card without cancellation must not be in the include_cancelled snapshot")
	}
	if !titles[prefix+"2998"] {
		t.Error("live card missing from the include_cancelled snapshot")
	}
}
