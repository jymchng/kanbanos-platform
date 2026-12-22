package integration

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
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
