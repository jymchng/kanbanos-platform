package integration

import (
	"slices"
	"strconv"
	"testing"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// TestFindTasks: the picker lookup finds the oldest cards as well, puts the
// card with the number asked for first, and stays inside the other filters.
func TestFindTasks(t *testing.T) {
	ctx, store, _, boardID := snapshotFixture(t)
	repo := postgres.NewTaskRepo(store)
	old := scalar[string](ctx, t, store, `SELECT id::text FROM tasks WHERE board_id = $1 ORDER BY number LIMIT 1`, boardID)
	number := scalar[int64](ctx, t, store, `SELECT number FROM tasks WHERE id = $1`, old)
	newest := scalar[string](ctx, t, store, `SELECT id::text FROM tasks WHERE board_id = $1 ORDER BY number DESC LIMIT 1`, boardID)
	mustExec(ctx, t, store, `UPDATE tasks SET title = 'Quixotic 100%_wizard' WHERE id = $1`, old)
	mustExec(ctx, t, store, `UPDATE tasks SET title = 'See card ' || $2::text WHERE id = $1`, newest, strconv.FormatInt(number, 10))
	// Behind the newest cards, where only the text index looks.
	mustExec(ctx, t, store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, triage_state)
		SELECT gen_random_uuid(), tenant_id, workspace_id, (SELECT max(number) FROM tasks) + g, type_key, 'Filler ' || g, workflow_key, workflow_version, state_key, 'find-filler', 'accepted'
		FROM tasks, generate_series(1, 2100) g WHERE id = $1`, old)
	t.Cleanup(func() { mustExec(ctx, t, store, `DELETE FROM tasks WHERE creator_id = 'find-filler'`) })

	board, elsewhere := boardID, "f0000000-0000-4000-8000-00000000dead"
	digits := strconv.FormatInt(number, 10)
	for name, tc := range map[string]struct {
		filter dtask.Filter
		want   []string
	}{
		"old card by title":     {dtask.Filter{Find: "quixotic"}, []string{old}},
		"wildcards are literal": {dtask.Filter{Find: "100%_wiz"}, []string{old}},
		"nothing":               {dtask.Filter{Find: "no such words"}, nil},
		"exact number":          {dtask.Filter{Find: "#" + digits, BoardID: &board}, []string{old}},
		"number, then text":     {dtask.Filter{Find: digits, BoardID: &board, StateKeys: nil}, []string{old, newest}},
		"other board":           {dtask.Filter{Find: "quixotic", BoardID: &elsewhere}, nil},
		"other workspace":       {dtask.Filter{Find: "#" + digits, WorkspaceID: elsewhere}, nil},
	} {
		items, total, err := repo.List(ctx, seedTenantID, tc.filter, pagination.PageRequest{Limit: 10})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var got []string
		for _, item := range items {
			got = append(got, item.ID)
		}
		if name == "number, then text" { // other cards may hold the digits as well
			got = slices.DeleteFunc(got, func(id string) bool { return !slices.Contains(tc.want, id) })
			if items[0].ID != old {
				t.Errorf("%s: first is %s, want the card with that number", name, items[0].ID)
			}
			slices.SortFunc(got, func(a, _ string) int { return map[bool]int{true: -1, false: 1}[a == old] })
		} else if int(total) != len(tc.want) {
			t.Errorf("%s: total %d", name, total)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
	if items, _, err := repo.List(ctx, "f0000000-0000-4000-8000-00000000beef", dtask.Filter{Find: "quixotic"}, pagination.PageRequest{Limit: 10}); err != nil || len(items) != 0 {
		t.Errorf("another tenant: %d cards, %v", len(items), err)
	}
}
