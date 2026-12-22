package integration

import (
	"slices"
	"strings"
	"testing"
	"time"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

type sortFixtureTask struct {
	id       string
	number   int64
	created  time.Time
	priority dtask.Priority
}

func compareInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// expectedSort returns the fixture order for one sort: the primary key, then
// the id tiebreaker, both in the requested direction.
func expectedSort(rows []sortFixtureTask, sort dtask.ListSort) []string {
	ordered := slices.Clone(rows)
	slices.SortFunc(ordered, func(a, b sortFixtureTask) int {
		var cmp int
		switch sort.Field {
		case dtask.SortCreatedAt:
			cmp = a.created.Compare(b.created)
		case dtask.SortPriority:
			cmp = compareInt64(int64(a.priority.Rank()), int64(b.priority.Rank()))
		default:
			cmp = compareInt64(a.number, b.number)
		}
		if cmp == 0 {
			cmp = strings.Compare(a.id, b.id)
		}
		if sort.Order == dtask.SortAscending {
			return cmp
		}
		return -cmp
	})
	out := make([]string, len(ordered))
	for i, row := range ordered {
		out[i] = row.id
	}
	return out
}

func TestTaskListSortingKeysetPages(t *testing.T) {
	ctx, store := requireDatabase(t)
	board := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
		VALUES ($1::uuid,$2::uuid,$3::uuid,$4,'Sort fixture','software_dev','test')`,
		board, seedTenantID, seedWorkspaceID, "sort-"+board)
	t.Cleanup(func() {
		mustExec(ctx, t, store, `DELETE FROM tasks WHERE board_id=$1::uuid`, board)
		mustExec(ctx, t, store, `DELETE FROM board_definitions WHERE id=$1::uuid`, board)
	})

	base := scalar[int64](ctx, t, store, `SELECT COALESCE(max(number),0) FROM tasks WHERE workspace_id=$1::uuid`, seedWorkspaceID)
	baseTime := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	priorities := []dtask.Priority{
		dtask.PriorityLow, dtask.PriorityCritical, "", dtask.PriorityMedium,
		dtask.PriorityHigh, dtask.PriorityLow, dtask.PriorityCritical,
	}
	rows := make([]sortFixtureTask, 0, len(priorities))
	for i, priority := range priorities {
		row := sortFixtureTask{
			id:       id.NewID(),
			number:   base + int64(i+1),
			created:  baseTime.Add(time.Duration((i*3)%5) * time.Minute),
			priority: priority,
		}
		mustExec(ctx, t, store, `INSERT INTO tasks
			(id, tenant_id, workspace_id, number, type_key, title, workflow_key,
			 workflow_version, state_key, priority, creator_id, board_id, created_at, updated_at)
			VALUES ($1::uuid,$2::uuid,$3::uuid,$4,'task',$5,'software_dev',1,'backlog',$6,$7,$8::uuid,$9,$9)`,
			row.id, seedTenantID, seedWorkspaceID, row.number, "Sort fixture",
			priority, seedHumanID, board, row.created)
		rows = append(rows, row)
	}

	repo := postgres.NewTaskRepo(store)
	for _, sort := range []dtask.ListSort{
		{Field: dtask.SortNumber, Order: dtask.SortDescending},
		{Field: dtask.SortNumber, Order: dtask.SortAscending},
		{Field: dtask.SortCreatedAt, Order: dtask.SortDescending},
		{Field: dtask.SortCreatedAt, Order: dtask.SortAscending},
		{Field: dtask.SortPriority, Order: dtask.SortDescending},
		{Field: dtask.SortPriority, Order: dtask.SortAscending},
	} {
		t.Run(string(sort.Field)+"-"+string(sort.Order), func(t *testing.T) {
			want := expectedSort(rows, sort)
			filter := dtask.Filter{BoardID: &board, Sort: sort}

			// Offset path: the same ORDER BY must hold without a cursor.
			items, total, err := repo.List(ctx, seedTenantID, filter, pagination.PageRequest{Limit: len(rows)})
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			if total != int64(len(rows)) {
				t.Errorf("total = %d, want %d", total, len(rows))
			}
			got := make([]string, len(items))
			for i, item := range items {
				got[i] = item.ID
			}
			if !slices.Equal(got, want) {
				t.Errorf("offset order = %v, want %v", got, want)
			}

			// Keyset path: walk every page and check order plus no duplicates.
			var cursor *pagination.NumberCursor
			got = got[:0]
			seen := map[string]bool{}
			for pages := 0; ; pages++ {
				if pages > len(rows) {
					t.Fatal("keyset pagination did not terminate")
				}
				page, total, err := repo.ListCursor(ctx, seedTenantID, filter, pagination.NumberCursorRequest{Limit: 2, Cursor: cursor})
				if err != nil {
					t.Fatalf("list cursor: %v", err)
				}
				if total != int64(len(rows)) {
					t.Errorf("cursor total = %d, want %d", total, len(rows))
				}
				for _, item := range page.Items {
					if seen[item.ID] {
						t.Errorf("task %s returned on more than one page", item.ID)
					}
					seen[item.ID] = true
					got = append(got, item.ID)
				}
				if !page.HasMore {
					break
				}
				cursor, err = pagination.DecodeNumberCursor(page.NextCursor)
				if err != nil || cursor == nil {
					t.Fatalf("decode next cursor %q: %v", page.NextCursor, err)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("keyset order = %v, want %v", got, want)
			}
			if len(seen) != len(rows) {
				t.Errorf("keyset returned %d unique tasks, want %d", len(seen), len(rows))
			}
		})
	}
}
