package integration

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestTaskTitleSearchUsesTrigramIndex guards the pg_trgm GIN index behind
// /tasks?q=. TaskRepo.buildTaskWhere filters with `title ILIKE '%q%'`, a
// leading-wildcard match no btree index can serve, so the planner must have
// tasks_title_trgm available to turn it into a bitmap index scan.
//
// The assertion is on EXPLAIN rather than on pg_indexes: an index that exists
// but cannot serve the predicate would still pass an existence check. The
// tenant-scoped production query adds a tenant_id predicate, for which the
// planner may legitimately prefer a tenant btree on a small table, so this
// explains the title predicate alone with sequential scans disabled. GIN only
// supports bitmap scans, so the trigram index must appear as a bitmap index
// scan whenever it is used. Needs a migrated database; skips otherwise.
func TestTaskTitleSearchUsesTrigramIndex(t *testing.T) {
	ctx, _ := requireDatabase(t)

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
	rows, err := conn.Query(ctx,
		`EXPLAIN SELECT id FROM tasks WHERE title ILIKE '%needle%'`)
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
		t.Errorf("title ILIKE is not served by tasks_title_trgm; plan:\n%s", plan.String())
	}
}
