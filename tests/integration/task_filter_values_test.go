package integration

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// TestTaskArrayFiltersMatchAnyValue checks the assignee and tag filters on a
// real database: the same cards as the `?|` operator they replaced, and the
// cards a plain reading of the arrays expects.
func TestTaskArrayFiltersMatchAnyValue(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewTaskRepo(store)

	odd := `a "quoted" \ <b>&é`
	arrays := [][]string{
		{},
		{"red"},
		{"red", "blue"},
		{"blue", "red", "green"},
		{"green"},
		{"re"},
		{"red "},
		{"Red"},
		{""},
		{odd},
		{`["red"]`},
	}
	boardID, tasks := fixtureBoard(t, ctx, store, len(arrays))
	for i, values := range arrays {
		raw, err := json.Marshal(values)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(ctx, t, store, `UPDATE tasks SET assignee_ids=$2::jsonb, tags=$2::jsonb WHERE id=$1::uuid`, tasks[i], string(raw))
	}

	list := func(t *testing.T, f dtask.Filter) []string {
		t.Helper()
		f.WorkspaceID, f.BoardID = seedWorkspaceID, &boardID
		items, total, err := repo.List(ctx, seedTenantID, f, pagination.PageRequest{Limit: 100})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		if total != int64(len(items)) {
			t.Errorf("total = %d for %d cards", total, len(items))
		}
		ids := []string{}
		for _, item := range items {
			ids = append(ids, item.ID)
		}
		slices.Sort(ids)
		return ids
	}

	for _, values := range [][]string{
		{"red"}, {"green"}, {"red", "green"}, {"red", "red"}, {"missing"}, {"missing", "blue"},
		{""}, {odd}, {`["red"]`}, {"re", "Red"},
	} {
		want, rest := []string{}, []string{}
		for i, array := range arrays {
			if slices.ContainsFunc(array, func(v string) bool { return slices.Contains(values, v) }) {
				want = append(want, tasks[i])
			} else {
				rest = append(rest, tasks[i])
			}
		}
		slices.Sort(want)
		slices.Sort(rest)
		for _, tc := range []struct {
			column           string
			include, exclude dtask.Filter
		}{
			{"assignee_ids", dtask.Filter{AssigneeIDs: values}, dtask.Filter{ExcludeAssigneeIDs: values}},
			{"tags", dtask.Filter{Tags: values}, dtask.Filter{ExcludeTags: values}},
		} {
			t.Run(fmt.Sprintf("%s %q", tc.column, values), func(t *testing.T) {
				rows, err := store.Query(ctx, `SELECT id::text FROM tasks WHERE board_id=$1::uuid AND `+tc.column+` ?| $2 ORDER BY id::text`, boardID, values)
				if err != nil {
					t.Fatal(err)
				}
				before, err := pgx.CollectRows(rows, pgx.RowTo[string])
				if err != nil {
					t.Fatal(err)
				}
				got := list(t, tc.include)
				if !slices.Equal(got, want) {
					t.Errorf("include = %v, want %v", got, want)
				}
				if !slices.Equal(got, before) {
					t.Errorf("include = %v, but ?| selects %v", got, before)
				}
				if got := list(t, tc.exclude); !slices.Equal(got, rest) {
					t.Errorf("exclude = %v, want the other cards %v", got, rest)
				}
			})
		}
	}

	t.Run("empty filter keeps every card", func(t *testing.T) {
		if got := list(t, dtask.Filter{AssigneeIDs: []string{}, Tags: []string{}}); len(got) != len(arrays) {
			t.Errorf("got %d cards, want %d", len(got), len(arrays))
		}
	})
	t.Run("unassigned is the empty array", func(t *testing.T) {
		if got := list(t, dtask.Filter{Unassigned: true}); !slices.Equal(got, tasks[:1]) {
			t.Errorf("got %v, want %v", got, tasks[:1])
		}
	})
}
