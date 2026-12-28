package integration

import (
	"slices"
	"testing"
	"time"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

func TestTaskDependenciesBlockAndFilter(t *testing.T) {
	ctx, store := requireDatabase(t)
	board, taskIDs := fixtureBoard(t, ctx, store, 3)
	a, b, c := taskIDs[0], taskIDs[1], taskIDs[2]
	repo := postgres.NewTaskRepo(store)

	link := func(from, to, typeKey string) *dtask.TaskRelationship {
		t.Helper()
		rel := &dtask.TaskRelationship{
			ID: id.NewID(), TenantID: seedTenantID,
			FromTaskID: from, ToTaskID: to, TypeKey: typeKey,
			CreatedBy: seedHumanID, CreatedAt: time.Now(),
		}
		if err := repo.CreateRelationship(ctx, rel); err != nil {
			t.Fatalf("create relationship: %v", err)
		}
		return rel
	}
	// B blocks A; C depends on A (the same edge A -> C stated backwards).
	link(b, a, dtask.RelBlocks)
	cDependsOnA := link(c, a, dtask.RelDependsOn)

	ids := func(blocked bool) []string {
		t.Helper()
		items, total, err := repo.List(ctx, seedTenantID, dtask.Filter{BoardID: &board, Blocked: &blocked}, pagination.PageRequest{Limit: 10})
		if err != nil {
			t.Fatalf("list blocked=%v: %v", blocked, err)
		}
		if total != int64(len(items)) {
			t.Errorf("blocked=%v total = %d, items = %d", blocked, total, len(items))
		}
		out := make([]string, len(items))
		for i, item := range items {
			out[i] = item.ID
		}
		slices.Sort(out)
		return out
	}

	wantBlocked := []string{a, c}
	slices.Sort(wantBlocked)
	if got := ids(true); !slices.Equal(got, wantBlocked) {
		t.Errorf("blocked ids = %v, want %v", got, wantBlocked)
	}
	if got, want := ids(false), []string{b}; !slices.Equal(got, want) {
		t.Errorf("unblocked ids = %v, want %v", got, want)
	}

	// A terminal blocker no longer blocks, without deleting the edge.
	mustExec(ctx, t, store, `UPDATE tasks SET state_key='completed' WHERE id=$1::uuid`, b)
	if task, err := repo.Get(ctx, seedTenantID, a); err != nil {
		t.Fatal(err)
	} else if task.Blocked {
		t.Error("A must be unblocked once B is terminal")
	}
	if got, want := ids(true), []string{c}; !slices.Equal(got, want) {
		t.Errorf("blocked ids after B completed = %v, want %v", got, want)
	}

	// Clearing A's remaining dependency unblocks C.
	if err := repo.DeleteRelationship(ctx, seedTenantID, cDependsOnA.ID); err != nil {
		t.Fatalf("delete relationship: %v", err)
	}
	if got := ids(true); len(got) != 0 {
		t.Errorf("blocked ids after clearing = %v, want none", got)
	}
}

func TestBoardDependenciesFeedTheGraph(t *testing.T) {
	ctx, store := requireDatabase(t)
	board, taskIDs := fixtureBoard(t, ctx, store, 3)
	repo := postgres.NewTaskRepo(store)
	link := func(from, to, typeKey string) {
		t.Helper()
		if err := repo.CreateRelationship(ctx, &dtask.TaskRelationship{
			ID: id.NewID(), TenantID: seedTenantID, FromTaskID: from, ToTaskID: to,
			TypeKey: typeKey, CreatedBy: seedHumanID, CreatedAt: time.Now(),
		}); err != nil {
			t.Fatalf("create relationship: %v", err)
		}
	}
	link(taskIDs[0], taskIDs[1], dtask.RelBlocks)
	link(taskIDs[2], taskIDs[1], dtask.RelDependsOn)

	rels, err := repo.ListBoardDependencies(ctx, seedTenantID, board, nil)
	if err != nil {
		t.Fatalf("list board dependencies: %v", err)
	}
	if len(rels) != 2 {
		t.Fatalf("board dependencies = %d, want 2: %+v", len(rels), rels)
	}
	got := map[string]bool{}
	for _, rel := range rels {
		got[rel.FromTaskID+"->"+rel.ToTaskID+":"+rel.TypeKey] = true
	}
	if !got[taskIDs[0]+"->"+taskIDs[1]+":"+dtask.RelBlocks] ||
		!got[taskIDs[2]+"->"+taskIDs[1]+":"+dtask.RelDependsOn] {
		t.Errorf("unexpected board dependencies: %+v", rels)
	}
}

// A board list may estimate its total, but not when a filter narrows it. Each
// case has more matches than the page, because a short page proves the total.
func TestBoardListTotalIsExactForEveryFilter(t *testing.T) {
	ctx, store := requireDatabase(t)
	board, taskIDs := fixtureBoard(t, ctx, store, 7)
	repo := postgres.NewTaskRepo(store)
	matches, rest := taskIDs[:3], taskIDs[3:]
	voter := id.NewID()
	for _, taskID := range matches {
		if err := repo.CreateRelationship(ctx, &dtask.TaskRelationship{ID: id.NewID(), TenantID: seedTenantID,
			FromTaskID: rest[0], ToTaskID: taskID, TypeKey: dtask.RelBlocks, CreatedBy: seedHumanID, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if err := repo.Vote(ctx, seedTenantID, taskID, voter); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(ctx, t, store, `UPDATE tasks SET resolution='duplicate', duplicate_of_task_id=$2::uuid, triage_state='pending'
		WHERE id = ANY($1::uuid[])`, matches, rest[0])

	blocked, notBlocked := true, false
	for name, tc := range map[string]struct {
		f    dtask.Filter
		want int64
	}{
		"blocked":     {dtask.Filter{Blocked: &blocked}, 3},
		"not blocked": {dtask.Filter{Blocked: &notBlocked}, 4},
		"voted by":    {dtask.Filter{VotedBy: voter}, 3},
		"min votes":   {dtask.Filter{MinVotes: 1}, 3},
		"resolution":  {dtask.Filter{Resolutions: []string{"duplicate"}}, 3},
		"duplicates":  {dtask.Filter{DuplicateOf: &rest[0]}, 3},
		"triage":      {dtask.Filter{TriageStates: []string{"pending"}}, 3},
	} {
		tc.f.BoardID, tc.f.ApproximateTotal = &board, true
		items, total, err := repo.List(ctx, seedTenantID, tc.f, pagination.PageRequest{Limit: 2})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(items) != 2 || total != tc.want {
			t.Errorf("%s: %d cards of %d, want 2 of %d", name, len(items), total, tc.want)
		}
	}
}
