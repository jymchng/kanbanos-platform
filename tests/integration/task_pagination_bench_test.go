package integration

import (
	"context"
	"fmt"
	"os"
	"testing"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

const (
	benchTasks   = 100000
	benchLimit   = 50
	benchDeep    = 99000
	benchShallow = 1000
)

func benchExec(ctx context.Context, b *testing.B, store *postgres.Store, sql string, args ...any) {
	b.Helper()
	if _, err := store.Exec(ctx, sql, args...); err != nil {
		b.Fatalf("%s: %v", sql, err)
	}
}

// benchCursor returns the keyset position that starts the page at offset
// depth: the last row of the preceding page, or nil for the first page.
func benchCursor(ctx context.Context, b *testing.B, store *postgres.Store, tenantID string, depth int) *pagination.NumberCursor {
	b.Helper()
	if depth == 0 {
		return nil
	}
	// Numbers are 1..benchTasks and unique in the fixture, so the row at
	// index depth-1 in (number DESC) order has this number.
	number := int64(benchTasks - (depth - 1))
	rows, err := store.Query(ctx, `SELECT id FROM tasks WHERE tenant_id=$1 AND number=$2`, tenantID, number)
	if err != nil {
		b.Fatalf("cursor row: %v", err)
	}
	defer rows.Close()
	if !rows.Next() {
		b.Fatalf("no task at number %d", number)
	}
	var taskID string
	if err := rows.Scan(&taskID); err != nil {
		b.Fatalf("scan cursor row: %v", err)
	}
	return &pagination.NumberCursor{Number: number, ID: taskID}
}

// BenchmarkTaskPaginationDepth compares offset and keyset pages at increasing
// depth on a 100k-task fixture. Offset must pay for the rows it discards, so
// its latency grows with the offset; keyset seeks straight to the cursor and
// stays flat. The benchmark fails when keyset stops being flat or offset stops
// growing. It needs a migrated database, like the other integration tests.
func BenchmarkTaskPaginationDepth(b *testing.B) {
	if os.Getenv("KANBANOS_INTEGRATION") != "1" {
		b.Skip("set KANBANOS_INTEGRATION=1 (plus a migrated Postgres) to run this benchmark")
	}
	ctx := context.Background()
	store, err := postgres.New(ctx, databaseURL(b))
	if err != nil {
		b.Fatalf("connect: %v", err)
	}
	b.Cleanup(store.Close)
	repo := postgres.NewTaskRepo(store)

	tenantID, workspaceID := id.NewID(), id.NewID()
	benchExec(ctx, b, store, `INSERT INTO tenants (id, name, slug) VALUES ($1, 'bench', $2)`, tenantID, "bench-"+tenantID)
	benchExec(ctx, b, store, `INSERT INTO workspaces (id, tenant_id, name, slug) VALUES ($1, $2, 'bench', $3)`, workspaceID, tenantID, "bench-"+workspaceID)
	b.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tenantID)
	})
	benchExec(ctx, b, store, `
		INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id)
		SELECT gen_random_uuid(), $1, $2, g, 'task', 'Benchmark task ' || g, 'default', 1, 'todo', 'bench'
		FROM generate_series(1, $3) g`, tenantID, workspaceID, benchTasks)
	benchExec(ctx, b, store, `ANALYZE tasks`)

	depths := []int{0, benchShallow, benchDeep}
	nsPerOp := map[string]float64{}
	for _, depth := range depths {
		cursor := benchCursor(ctx, b, store, tenantID, depth)
		offsetKey := fmt.Sprintf("offset/depth-%d", depth)
		b.Run(offsetKey, func(b *testing.B) {
			page := pagination.PageRequest{Limit: benchLimit, Offset: depth}
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := repo.List(ctx, tenantID, dtask.Filter{}, page); err != nil {
					b.Fatal(err)
				}
			}
			nsPerOp[offsetKey] = float64(b.Elapsed().Nanoseconds()) / float64(b.N)
		})
		keysetKey := fmt.Sprintf("keyset/depth-%d", depth)
		b.Run(keysetKey, func(b *testing.B) {
			req := pagination.NumberCursorRequest{Limit: benchLimit, Cursor: cursor}
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := repo.ListCursor(ctx, tenantID, dtask.Filter{}, req); err != nil {
					b.Fatal(err)
				}
			}
			nsPerOp[keysetKey] = float64(b.Elapsed().Nanoseconds()) / float64(b.N)
		})
	}

	// b.Run honours -bench filters, so only assert when every case ran.
	if len(nsPerOp) != len(depths)*2 {
		return
	}
	keysetFirst, keysetDeep := nsPerOp["keyset/depth-0"], nsPerOp[fmt.Sprintf("keyset/depth-%d", benchDeep)]
	offsetFirst, offsetDeep := nsPerOp["offset/depth-0"], nsPerOp[fmt.Sprintf("offset/depth-%d", benchDeep)]
	if keysetDeep > keysetFirst*1.5 {
		b.Errorf("keyset page grew with depth: %.0f ns/op at 0, %.0f ns/op at %d", keysetFirst, keysetDeep, benchDeep)
	}
	if offsetDeep < offsetFirst*1.5 {
		b.Errorf("offset page did not grow with depth: %.0f ns/op at 0, %.0f ns/op at %d", offsetFirst, offsetDeep, benchDeep)
	}
	b.Logf("ns/op: keyset first=%.0f deep=%.0f | offset first=%.0f deep=%.0f",
		keysetFirst, keysetDeep, offsetFirst, offsetDeep)
}
