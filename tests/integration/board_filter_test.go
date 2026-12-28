package integration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	appboard "github.com/kanbanos/platform/internal/application/board"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// TestBoardFilterSearchesEveryCard: each board filter finds the oldest cards
// of a board whose snapshot holds only the newest ones.
func TestBoardFilterSearchesEveryCard(t *testing.T) {
	ctx, store, boards, boardID := snapshotFixture(t)
	rows, err := store.Query(ctx, `SELECT id::text FROM tasks WHERE board_id = $1 ORDER BY number LIMIT 3`, boardID)
	if err != nil {
		t.Fatal(err)
	}
	var old []string // cancelled, in review
	for rows.Next() {
		var taskID string
		if err := rows.Scan(&taskID); err != nil {
			t.Fatal(err)
		}
		old = append(old, taskID)
	}
	rows.Close()

	component, version, milestone, person := id.NewID(), id.NewID(), id.NewID(), id.NewID()
	mustExec(ctx, t, store, `INSERT INTO components (id, tenant_id, workspace_id, key, name) VALUES ($1,$2,$3,$4,$4)`, component, seedTenantID, seedWorkspaceID, "c-"+component)
	mustExec(ctx, t, store, `INSERT INTO versions (id, tenant_id, workspace_id, name) VALUES ($1,$2,$3,$4)`, version, seedTenantID, seedWorkspaceID, "v-"+version)
	mustExec(ctx, t, store, `INSERT INTO milestones (id, tenant_id, workspace_id, name) VALUES ($1,$2,$3,$4)`, milestone, seedTenantID, seedWorkspaceID, "m-"+milestone)
	mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, username, display_name) VALUES ($1,$2,'human',$3,'Zoë Quartz')`, person, seedTenantID, "u-"+person)
	t.Cleanup(func() {
		for table, row := range map[string]string{"components": component, "versions": version, "milestones": milestone, "identities": person} {
			_, _ = store.Exec(context.Background(), `DELETE FROM `+table+` WHERE id = $1::uuid`, row)
		}
	})
	// Every other card is assigned, so "nobody" can select one card too.
	mustExec(ctx, t, store, `UPDATE tasks SET assignee_ids = '["someone"]' WHERE board_id = $1`, boardID)
	mustExec(ctx, t, store, `UPDATE tasks SET title = 'Save 100%_done \ now', description = 'hidden words', type_key = 'zebra',
		priority = 'critical', tags = '["alpha beta","gamma"]', milestone_id = $2, assignee_ids = jsonb_build_array($3::text) WHERE id = $1`, old[0], milestone, person)
	mustExec(ctx, t, store, `UPDATE tasks SET assignee_ids = '[]' WHERE id = $1`, old[1])
	mustExec(ctx, t, store, `INSERT INTO task_components (task_id, component_id) VALUES ($1,$2)`, old[0], component)
	mustExec(ctx, t, store, `INSERT INTO task_fix_versions (task_id, version_id) VALUES ($1,$2)`, old[0], version)
	number := scalar[string](ctx, t, store, `SELECT number::text FROM tasks WHERE id = $1`, old[0])

	first, none := old[:1], []string{}
	for name, tc := range map[string]struct {
		filter dtask.Filter
		want   []string
	}{
		"title":                 {dtask.Filter{CardText: "save 100%_DONE \\"}, first},
		"wildcard is literal":   {dtask.Filter{CardText: "save%now"}, none},
		"description":           {dtask.Filter{CardText: "hidden words"}, none},
		"number to priority":    {dtask.Filter{CardText: number + " zebra critical"}, first},
		"tag":                   {dtask.Filter{CardText: "beta gamma"}, first},
		"assignee name":         {dtask.Filter{CardText: "zoë q"}, first},
		"type":                  {dtask.Filter{TypeKeys: []string{"zebra"}}, first},
		"priority":              {dtask.Filter{Priorities: []string{"critical"}}, first},
		"assignee":              {dtask.Filter{AssigneeIDs: []string{person}}, first},
		"nobody":                {dtask.Filter{Unassigned: true}, old[1:2]},
		"assignee or nobody":    {dtask.Filter{AssigneeIDs: []string{person}, OrUnassigned: true}, old[:2]},
		"tags are alternatives": {dtask.Filter{Tags: []string{"gamma", "other"}}, first},
		"milestone":             {dtask.Filter{MilestoneIDs: []string{milestone}}, first},
		"component":             {dtask.Filter{ComponentIDs: []string{component, "not-a-uuid"}}, first},
		"fix version":           {dtask.Filter{FixVersionIDs: []string{version}}, first},
		"filters combine":       {dtask.Filter{Tags: []string{"gamma"}, TypeKeys: []string{"task"}}, none},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := boards.Snapshot(ctx, seedTenantID, appboard.SnapshotOptions{BoardID: boardID, Limit: 100, Filter: &tc.filter})
			if err != nil {
				t.Fatal(err)
			}
			review := snapshotColumn(t, s, "review")
			got := []string{}
			for _, card := range review.Cards {
				got = append(got, card.ID)
			}
			want := slices.Clone(tc.want)
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) || s.Total != len(want) || review.CardCount != len(want) || s.Truncated {
				t.Errorf("cards = %v (total %d, column %d, truncated %v), want %v", got, s.Total, review.CardCount, s.Truncated, want)
			}
			// The WIP limit is about all work in the column.
			if want := snapshotReview - snapshotCancelled; review.WIPUsage != want || !review.OverLimit {
				t.Errorf("review wip = %d, over = %v, want %d, true", review.WIPUsage, review.OverLimit, want)
			}
		})
	}

	t.Run("more matches than the limit", func(t *testing.T) {
		cancelled := false
		s, err := boards.Snapshot(ctx, seedTenantID, appboard.SnapshotOptions{BoardID: boardID, Limit: 10, Filter: &dtask.Filter{Cancelled: &cancelled}})
		if err != nil {
			t.Fatal(err)
		}
		if backlog := snapshotColumn(t, s, "backlog"); len(backlog.Cards) != 10 || !s.Truncated ||
			s.Total != snapshotCards-snapshotCancelled || backlog.CardCount != snapshotCards-snapshotReview {
			t.Errorf("cards = %d, truncated = %v, total = %d, backlog = %d", len(backlog.Cards), s.Truncated, s.Total, backlog.CardCount)
		}
	})
	t.Run("another tenant", func(t *testing.T) {
		n, err := postgres.NewTaskRepo(store).Count(ctx, id.NewID(), dtask.Filter{BoardID: &boardID, CardText: "save"})
		if err != nil || n != 0 {
			t.Errorf("another tenant sees %d cards, %v", n, err)
		}
	})
}

// TestCardTextExamples runs the examples that boardFilters.ts is tested with
// against the server's SQL, so both text filters keep the same rules.
func TestCardTextExamples(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/features/board/cardTextExamples.json")
	if err != nil {
		t.Fatal(err)
	}
	var examples []struct {
		Name string
		Card struct {
			Title, Priority string
			Number          int64
			TypeKey         string `json:"type_key"`
			StateKey        string `json:"state_key"`
			Cancelled       bool
			Tags, Assignees []string
		}
		Find, Miss []string
	}
	if err := json.Unmarshal(raw, &examples); err != nil {
		t.Fatal(err)
	}
	if len(examples) == 0 {
		t.Fatal("no examples")
	}
	ctx, store := requireDatabase(t)
	repo := postgres.NewTaskRepo(store)
	boardID, tasks := fixtureBoard(t, ctx, store, len(examples))
	for i, e := range examples {
		t.Run(e.Name, func(t *testing.T) {
			people := []string{}
			for _, name := range e.Card.Assignees {
				person := id.NewID()
				mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, username, display_name) VALUES ($1,$2,'human',$3,$4)`,
					person, seedTenantID, "u-"+person, name)
				t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM identities WHERE id = $1`, person) })
				people = append(people, person)
			}
			mustExec(ctx, t, store, `UPDATE tasks SET title=$2, number=$3, type_key=$4, priority=$5, state_key=$6,
				cancelled_at=CASE WHEN $7 THEN now() END, tags=to_jsonb($8::text[]), assignee_ids=to_jsonb($9::text[]) WHERE id=$1`,
				tasks[i], e.Card.Title, e.Card.Number, e.Card.TypeKey, e.Card.Priority, e.Card.StateKey, e.Card.Cancelled, e.Card.Tags, people)
			matches := func(text string) bool {
				// The handler trims the text, like the browser.
				found, err := repo.ListForBoard(ctx, seedTenantID, dtask.Filter{BoardID: &boardID, CardText: strings.TrimSpace(text)}, 100)
				if err != nil {
					t.Fatal(err)
				}
				return slices.ContainsFunc(found, func(c dtask.Task) bool { return c.ID == tasks[i] })
			}
			for _, text := range e.Find {
				if !matches(text) {
					t.Errorf("%q does not find the card", text)
				}
			}
			for _, text := range e.Miss {
				if matches(text) {
					t.Errorf("%q finds the card", text)
				}
			}
		})
	}
}

// TestCardTextSearchUsesItsIndex: the filter repeats the expression that
// tasks_card_text_trgm indexes; if one changes alone, the index is useless.
func TestCardTextSearchUsesItsIndex(t *testing.T) {
	recorder := &sqlRecorder{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(recorder))
	boardID, tasks := fixtureBoard(t, ctx, store, 1)
	crowdTasks(ctx, t, store, tasks[0])
	recorder.take()
	if _, err := postgres.NewTaskRepo(store).CountPerState(ctx, seedTenantID, dtask.Filter{BoardID: &boardID, CardText: "quarterly audit"}); err != nil {
		t.Fatal(err)
	}
	queries := recorder.take()
	if len(queries) != 1 {
		t.Fatalf("ran %d statements, want 1", len(queries))
	}
	if plan := explainWithoutSeqScan(ctx, t, queries[0]); !strings.Contains(plan, "tasks_card_text_trgm") {
		t.Errorf("the search does not use tasks_card_text_trgm; plan:\n%s", plan)
	}
}

// TestTextSearchIsPlannedForItsText: a prepared text search gets one plan for
// all texts after five runs, which ignores the trigram indexes.
func TestTextSearchIsPlannedForItsText(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewTaskRepo(store)
	boardID, _ := fixtureBoard(t, ctx, store, 1)
	for _, f := range []dtask.Filter{
		{BoardID: &boardID, CardText: "fixture"},
		{BoardID: &boardID, Search: "fixture"},
	} {
		// One transaction keeps every statement on one connection.
		err := store.InTx(ctx, func(ctx context.Context) error {
			_, listErr := repo.ListForBoard(ctx, seedTenantID, f, 10)
			_, _, pageErr := repo.List(ctx, seedTenantID, f, pagination.PageRequest{Limit: 10})
			_, _, cursorErr := repo.ListCursor(ctx, seedTenantID, f, pagination.NumberCursorRequest{Limit: 10})
			_, countErr := repo.CountPerState(ctx, seedTenantID, f)
			if err := errors.Join(listErr, pageErr, cursorErr, countErr); err != nil {
				return err
			}
			if n := scalar[int](ctx, t, store, `SELECT count(*) FROM pg_prepared_statements WHERE statement LIKE 'SELECT%FROM tasks WHERE% ILIKE $%' AND statement NOT LIKE '%pg_prepared_statements%'`); n != 0 {
				t.Errorf("%d text searches (%+v) are prepared for any text", n, f)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// crowdTasks copies a card 5,000 times onto its board and refreshes the
// statistics, so that the plan does not depend on what other tests left.
func crowdTasks(ctx context.Context, t *testing.T, store *postgres.Store, taskID string) {
	t.Helper()
	const marker = "task-crowd"
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM tasks WHERE creator_id = $1`, marker)
	})
	mustExec(ctx, t, store, `
		INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id)
		SELECT gen_random_uuid(), tenant_id, workspace_id, 50000000 + n, type_key, 'Crowd ' || md5(n::text), workflow_key, workflow_version, state_key, $2, board_id
		FROM tasks, generate_series(1, 5000) n WHERE id = $1`, taskID, marker)
	mustExec(ctx, t, store, `VACUUM ANALYZE tasks`)
}

// TestTaskListClassificationFilters: the ids that GET /tasks accepts select
// the cards that carry them, and several ids are alternatives.
func TestTaskListClassificationFilters(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewTaskRepo(store)
	boardID, tasks := fixtureBoard(t, ctx, store, 3)
	component, version, milestone := id.NewID(), id.NewID(), id.NewID()
	mustExec(ctx, t, store, `INSERT INTO components (id, tenant_id, workspace_id, key, name) VALUES ($1,$2,$3,$4,$4)`, component, seedTenantID, seedWorkspaceID, "c-"+component)
	mustExec(ctx, t, store, `INSERT INTO versions (id, tenant_id, workspace_id, name) VALUES ($1,$2,$3,$4)`, version, seedTenantID, seedWorkspaceID, "v-"+version)
	mustExec(ctx, t, store, `INSERT INTO milestones (id, tenant_id, workspace_id, name) VALUES ($1,$2,$3,$4)`, milestone, seedTenantID, seedWorkspaceID, "m-"+milestone)
	t.Cleanup(func() {
		for table, row := range map[string]string{"components": component, "versions": version, "milestones": milestone} {
			_, _ = store.Exec(context.Background(), `DELETE FROM `+table+` WHERE id = $1::uuid`, row)
		}
	})
	mustExec(ctx, t, store, `INSERT INTO task_components (task_id, component_id) VALUES ($1,$2)`, tasks[0], component)
	mustExec(ctx, t, store, `INSERT INTO task_affects_versions (task_id, version_id) VALUES ($1,$2)`, tasks[1], version)
	mustExec(ctx, t, store, `INSERT INTO task_fix_versions (task_id, version_id) VALUES ($1,$2)`, tasks[2], version)
	mustExec(ctx, t, store, `UPDATE tasks SET milestone_id = $2 WHERE id = $1`, tasks[2], milestone)
	for name, tc := range map[string]struct {
		filter dtask.Filter
		want   string
	}{
		"component":       {dtask.Filter{ComponentIDs: []string{id.NewID(), component}}, tasks[0]},
		"affects version": {dtask.Filter{AffectsVersionIDs: []string{id.NewID(), version}}, tasks[1]},
		"fix version":     {dtask.Filter{FixVersionIDs: []string{version}}, tasks[2]},
		"milestone":       {dtask.Filter{MilestoneIDs: []string{milestone}}, tasks[2]},
	} {
		tc.filter.BoardID = &boardID
		tc.filter.ApproximateTotal = true // as a board listing; the filter makes the total exact
		found, total, err := repo.List(ctx, seedTenantID, tc.filter, pagination.PageRequest{Limit: 10})
		if err != nil || total != 1 || len(found) != 1 || found[0].ID != tc.want {
			t.Errorf("%s: %d cards, total %d, %v; want only %s", name, len(found), total, err, tc.want)
		}
	}
}
