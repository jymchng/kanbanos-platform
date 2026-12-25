package integration

import (
	"context"
	"slices"
	"testing"

	appboard "github.com/kanbanos/platform/internal/application/board"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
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
