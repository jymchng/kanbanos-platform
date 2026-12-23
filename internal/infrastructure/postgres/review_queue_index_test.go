package postgres

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The review queue filters on (tenant_id, reviewer_id, status) and orders by
// requested_at. Guard the migration that makes one index serve both.
func TestReviewQueueIndexCoversFilterAndSort(t *testing.T) {
	up := readMigration(t, "000034_task_reviews_reviewer_requested_idx.up.sql")
	index := up[strings.Index(up, "ON task_reviews"):]
	columns := []string{"tenant_id", "reviewer_id", "status", "requested_at"}
	position := -1
	for _, column := range columns {
		next := strings.Index(index, column)
		if next <= position {
			t.Fatalf("index columns out of order: %q missing after position %d in %q", column, position, index)
		}
		position = next
	}

	down := readMigration(t, "000034_task_reviews_reviewer_requested_idx.down.sql")
	if !strings.Contains(down, "DROP INDEX IF EXISTS task_reviews_reviewer_requested_idx") {
		t.Fatalf("down migration does not drop the index: %q", down)
	}
}

// The requested_at index has the old index's prefix, so keeping both only
// costs writes.
func TestRedundantReviewerIndexIsDropped(t *testing.T) {
	up := readMigration(t, "000035_task_reviews_drop_redundant_reviewer_idx.up.sql")
	if !strings.Contains(up, "DROP INDEX IF EXISTS task_reviews_reviewer_idx") {
		t.Fatalf("up migration does not drop the redundant index: %q", up)
	}
	down := readMigration(t, "000035_task_reviews_drop_redundant_reviewer_idx.down.sql")
	if !strings.Contains(down, "CREATE INDEX IF NOT EXISTS task_reviews_reviewer_idx") {
		t.Fatalf("down migration does not restore the index: %q", down)
	}
}

func readMigration(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", name))
	if err != nil {
		t.Fatalf("read migration %s: %v", name, err)
	}
	return string(data)
}
