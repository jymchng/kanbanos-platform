package integration

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// seedTitleSearchTasks creates an isolated board with count tasks in the
// seeded tenant/workspace and removes them when the test ends. Enough rows are
// needed for the planner to prefer a GIN index over the tenant btree:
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
		INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, description, assignee_ids, tags, workflow_key, workflow_version, state_key, creator_id, board_id)
		SELECT gen_random_uuid(), $3::uuid, $1::uuid, bumped.start + g - 1, 'task',
		       CASE WHEN g % 100 = 0 THEN 'Needle tenant search ' || g ELSE 'Filler tenant search ' || g END,
		       CASE WHEN g % 100 = 1 THEN 'Needle in the description ' || g ELSE 'Filler description ' || g END,
		       CASE WHEN g % 100 = 2 THEN '["explain-user"]'::jsonb ELSE jsonb_build_array('user-' || g % 50) END,
		       CASE WHEN g % 100 = 3 THEN '["explain-tag"]'::jsonb ELSE '[]'::jsonb END,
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

// filterSQLRecorder keeps the statements a store really sends, so the plans
// below are of the production SQL and cannot drift from buildTaskWhere.
type filterSQLRecorder struct {
	mu      sync.Mutex
	queries []pgx.TraceQueryStartData
}

func (r *filterSQLRecorder) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queries = append(r.queries, data)
	return ctx
}

func (r *filterSQLRecorder) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// countQuery returns the last recorded COUNT(*) over tasks.
func (r *filterSQLRecorder) countQuery(t *testing.T) pgx.TraceQueryStartData {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, q := range slices.Backward(r.queries) {
		if strings.HasPrefix(q.SQL, "SELECT count(*) FROM tasks WHERE") {
			return q
		}
	}
	t.Fatal("the task list sent no count query")
	return pgx.TraceQueryStartData{}
}

// TestTaskFiltersUseTheirGinIndexes runs the real task list with each filter
// and explains the count query it sent: that is the statement that always has
// to find every match. (The page query may legitimately walk a number index
// instead and stop at its limit.)
//
// On a small fixture the tenant btree legitimately wins: scanning 5,000 rows
// of one tenant is cheap, while a GIN scan pays a high startup cost. Raising
// cpu_index_tuple_cost prices that tenant walk at what it becomes as a tenant
// grows. Only the cost model changes: an index that cannot serve the condition
// still does not appear in the plan.
func TestTaskFiltersUseTheirGinIndexes(t *testing.T) {
	recorder := &filterSQLRecorder{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(recorder))
	seedTitleSearchTasks(t, ctx, store, 5000)
	repo := postgres.NewTaskRepo(store)

	conn, err := pgx.Connect(ctx, databaseURL(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	for _, setting := range []string{`SET enable_seqscan = off`, `SET cpu_index_tuple_cost = 0.5`} {
		if _, err := conn.Exec(ctx, setting); err != nil {
			t.Fatalf("%s: %v", setting, err)
		}
	}

	for _, tc := range []struct {
		name    string
		filter  dtask.Filter
		total   int64
		indexes []string
	}{
		{"text", dtask.Filter{Search: "needle"}, 100, []string{"tasks_title_trgm", "tasks_description_trgm"}},
		{"assignee", dtask.Filter{AssigneeIDs: []string{"explain-user"}}, 50, []string{"tasks_assignee_gin"}},
		{"assignees", dtask.Filter{AssigneeIDs: []string{"explain-user", "nobody"}}, 50, []string{"tasks_assignee_gin"}},
		{"tag", dtask.Filter{Tags: []string{"explain-tag"}}, 50, []string{"tasks_tags_gin"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.filter.WorkspaceID = seedWorkspaceID
			_, total, err := repo.List(ctx, seedTenantID, tc.filter, pagination.PageRequest{Limit: 10})
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			if total != tc.total {
				t.Errorf("total = %d, want %d", total, tc.total)
			}
			query := recorder.countQuery(t)
			rows, err := conn.Query(ctx, `EXPLAIN `+query.SQL, query.Args...)
			if err != nil {
				t.Fatalf("explain: %v", err)
			}
			lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				t.Fatalf("explain: %v", err)
			}
			plan := strings.Join(lines, "\n")
			for _, index := range tc.indexes {
				if !strings.Contains(plan, "Bitmap Index Scan on "+index) {
					t.Errorf("the %s filter is not served by %s; plan:\n%s", tc.name, index, plan)
				}
			}
		})
	}
}
