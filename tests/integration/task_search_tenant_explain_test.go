package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
)

// seedTitleSearchTasks creates an isolated board with count tasks in the
// seeded tenant/workspace and removes them when the test ends. Enough rows are
// needed for the planner to prefer the trigram index over the tenant btree:
// with a handful of rows the tenant index is cheap and legitimately wins.
func seedTitleSearchTasks(tb testing.TB, ctx context.Context, store *postgres.Store, count int) string {
	tb.Helper()
	boardID := id.NewID()
	if _, err := store.Exec(ctx, `
		INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
		VALUES ($1::uuid,$2,$3,$4,'Search explain board','software_dev','test')`,
		boardID, seedTenantID, seedWorkspaceID, "search-explain-"+boardID); err != nil {
		tb.Fatalf("create fixture board: %v", err)
	}
	tb.Cleanup(func() {
		clean := context.Background()
		if _, err := store.Exec(clean, `DELETE FROM tasks WHERE board_id = $1::uuid`, boardID); err != nil {
			tb.Errorf("delete fixture tasks: %v", err)
		}
		if _, err := store.Exec(clean, `DELETE FROM board_definitions WHERE id = $1::uuid`, boardID); err != nil {
			tb.Errorf("delete fixture board: %v", err)
		}
	})

	// Take task numbers from the workspace sequence, exactly like the task
	// repository does, so the fixture cannot collide with real tasks.
	if _, err := store.Exec(ctx, `
		WITH bumped AS (
			INSERT INTO workspace_sequences (workspace_id, next_number) VALUES ($1::uuid, $2 + 1)
			ON CONFLICT (workspace_id) DO UPDATE SET next_number = workspace_sequences.next_number + $2
			RETURNING next_number - $2 AS start
		)
		INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id)
		SELECT gen_random_uuid(), $3::uuid, $1::uuid, bumped.start + g - 1, 'task',
		       CASE WHEN g % 100 = 0 THEN 'Needle tenant search ' || g ELSE 'Filler tenant search ' || g END,
		       'software_dev', 1, 'backlog', 'test', $4::uuid
		FROM bumped, generate_series(1, $2::int) g`,
		seedWorkspaceID, count, seedTenantID, boardID); err != nil {
		tb.Fatalf("create fixture tasks: %v", err)
	}
	if _, err := store.Exec(ctx, `ANALYZE tasks`); err != nil {
		tb.Fatalf("analyze tasks: %v", err)
	}
	return boardID
}

// TestTenantScopedTitleSearchUsesTrigramIndex covers the real /tasks?q= shape:
// the tenant predicate is present as well as the leading-wildcard title match.
//
// On a small fixture the tenant btree legitimately wins: scanning 5,000 rows
// of one tenant is cheap, while a GIN scan pays a high startup cost. Raising
// cpu_index_tuple_cost prices that tenant walk at what it becomes as a tenant
// grows, so the planner has to weigh the few trigram matches instead. The
// query stays the production one; only the cost model is made less optimistic
// about the btree.
func TestTenantScopedTitleSearchUsesTrigramIndex(t *testing.T) {
	ctx, store := requireDatabase(t)
	seedTitleSearchTasks(t, ctx, store, 5000)

	// A dedicated connection: enable_seqscan is a session setting, and the
	// store's Query/Exec helpers use the pool, not a pinned connection.
	conn, err := pgx.Connect(ctx, databaseURL(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })

	if _, err := conn.Exec(ctx, `SET enable_seqscan = off`); err != nil {
		t.Fatalf("disable sequential scans: %v", err)
	}
	if _, err := conn.Exec(ctx, `SET cpu_index_tuple_cost = 0.5`); err != nil {
		t.Fatalf("raise index tuple cost: %v", err)
	}
	rows, err := conn.Query(ctx,
		`EXPLAIN SELECT id FROM tasks
		 WHERE tenant_id = $1 AND archived_at IS NULL AND title ILIKE $2
		 ORDER BY number DESC LIMIT 50`,
		seedTenantID, "%needle%")
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer rows.Close()

	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		plan.WriteString(line)
		plan.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read plan: %v", err)
	}
	if !strings.Contains(plan.String(), "Bitmap Index Scan on tasks_title_trgm") {
		t.Errorf("tenant-scoped title ILIKE is not served by tasks_title_trgm; plan:\n%s", plan.String())
	}
}
