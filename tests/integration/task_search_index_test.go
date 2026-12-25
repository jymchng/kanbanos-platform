package integration

import (
	"strings"
	"testing"
)

// TestTaskTitleSearchIndex guards the pg_trgm GIN index behind /tasks?q=.
// TaskRepo.buildTaskWhere filters title and description with ILIKE '%q%', which
// no btree index can serve; TestTaskFiltersUseTheirGinIndexes covers the plan. Needs a migrated database; skips otherwise like the other
// integration tests.
func TestTaskTitleSearchIndex(t *testing.T) {
	ctx, store := requireDatabase(t)

	extension := scalar[bool](ctx, t, store,
		`SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_trgm')`)
	if !extension {
		t.Fatal("pg_trgm extension is not installed (migration 000017)")
	}

	present := scalar[bool](ctx, t, store, `
		SELECT EXISTS (
			SELECT 1 FROM pg_indexes
			WHERE schemaname = current_schema() AND tablename = 'tasks' AND indexname = 'tasks_title_trgm'
		)`)
	if !present {
		t.Fatal("tasks_title_trgm index is missing (migration 000017)")
	}

	definition := scalar[string](ctx, t, store, `
		SELECT indexdef FROM pg_indexes
		WHERE schemaname = current_schema() AND tablename = 'tasks' AND indexname = 'tasks_title_trgm'`)
	for _, want := range []string{"USING gin", "gin_trgm_ops"} {
		if !strings.Contains(definition, want) {
			t.Errorf("tasks_title_trgm = %q, want it to contain %q", definition, want)
		}
	}
}
