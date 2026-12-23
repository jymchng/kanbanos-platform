package integration

import (
	"context"
	"testing"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

func TestTaskWatchersVotesAndVoteSort(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewTaskRepo(store)
	first, second := id.NewID(), id.NewID()
	insert := func(taskID string) {
		mustExec(ctx, t, store, `
			WITH n AS (
				INSERT INTO workspace_sequences (workspace_id, next_number) VALUES ($3::uuid, 2)
				ON CONFLICT (workspace_id) DO UPDATE SET next_number = workspace_sequences.next_number + 1
				RETURNING next_number - 1 AS number
			)
			INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id)
			SELECT $1::uuid,$2::uuid,$3::uuid,n.number,'task','Vote fixture','software_dev',1,'backlog','test' FROM n`,
			taskID, seedTenantID, seedWorkspaceID)
	}
	insert(first)
	insert(second)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM tasks WHERE id = ANY($1::uuid[])`, []string{first, second})
	})

	if err := repo.Watch(ctx, seedTenantID, first, "u1"); err != nil {
		t.Fatalf("watch: %v", err)
	}
	for _, identity := range []string{"u1", "u2"} {
		if err := repo.Vote(ctx, seedTenantID, second, identity); err != nil {
			t.Fatalf("vote %s: %v", identity, err)
		}
	}
	engagement, err := repo.Engagement(ctx, seedTenantID, second, "u1")
	if err != nil {
		t.Fatalf("engagement: %v", err)
	}
	if !engagement.Voted || engagement.VoteCount != 2 || engagement.Watching {
		t.Fatalf("engagement = %+v, want voted with 2 votes and not watching", engagement)
	}
	firstEngagement, err := repo.Engagement(ctx, seedTenantID, first, "u1")
	if err != nil || !firstEngagement.Watching || len(firstEngagement.WatcherIDs) != 1 {
		t.Fatalf("watcher engagement = %+v, %v", firstEngagement, err)
	}

	items, total, err := repo.List(ctx, seedTenantID, dtask.Filter{WorkspaceID: seedWorkspaceID, VotedBy: "u1"},
		pagination.PageRequest{Limit: 10})
	if err != nil {
		t.Fatalf("list voted: %v", err)
	}
	if total < 1 || len(items) != 1 || items[0].ID != second {
		t.Fatalf("voted filter = %d items (total %d), want the voted task", len(items), total)
	}

	sorted, _, err := repo.List(ctx, seedTenantID, dtask.Filter{WorkspaceID: seedWorkspaceID, Sort: dtask.ListSort{Field: dtask.SortVotes}},
		pagination.PageRequest{Limit: 10})
	if err != nil {
		t.Fatalf("list sorted: %v", err)
	}
	if len(sorted) < 2 || sorted[0].ID != second {
		t.Fatalf("vote sort first = %+v, want the 2-vote task", sorted[0])
	}
}
