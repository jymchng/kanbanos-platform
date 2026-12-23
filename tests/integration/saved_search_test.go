package integration

import (
	"context"
	"testing"
	"time"

	dsearch "github.com/kanbanos/platform/internal/domain/search"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

func TestSavedSearchRepoAndQueryFilter(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewSavedSearchRepo(store)
	now := time.Now().UTC().Truncate(time.Second)

	saved := &dsearch.SavedSearch{
		ID: id.NewID(), TenantID: seedTenantID, OwnerID: "query-owner",
		Name: "saved-" + id.NewID(), Query: "state = backlog", Shared: false,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := repo.Create(ctx, saved); err != nil {
		t.Fatalf("create saved search: %v", err)
	}
	t.Cleanup(func() {
		_ = repo.Delete(context.Background(), seedTenantID, saved.ID)
	})
	if got, err := repo.Get(ctx, seedTenantID, saved.ID); err != nil || got.Name != saved.Name {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if items, total, err := repo.List(ctx, seedTenantID, "another-user", pagination.PageRequest{Limit: 10}); err != nil || total != 0 || len(items) != 0 {
		t.Errorf("private search leaked: %d items, total %d, err %v", len(items), total, err)
	}
	saved.Shared = true
	saved.UpdatedAt = now.Add(time.Minute)
	if err := repo.Update(ctx, saved); err != nil {
		t.Fatalf("update: %v", err)
	}
	if items, total, err := repo.List(ctx, seedTenantID, "another-user", pagination.PageRequest{Limit: 10}); err != nil || total != 1 || len(items) != 1 {
		t.Errorf("shared search not listed: %d items, total %d, err %v", len(items), total, err)
	}

	// The query filter's negated and relationship predicates run as SQL.
	first, second := id.NewID(), id.NewID()
	for _, row := range []struct {
		taskID   string
		state    string
		tags     string
		assignee string
		created  time.Time
	}{
		{first, "backlog", `["keep"]`, `["u1"]`, now.Add(-2 * time.Hour)},
		{second, "done", `["drop"]`, `["u2"]`, now},
	} {
		mustExec(ctx, t, store, `
			WITH n AS (
				INSERT INTO workspace_sequences (workspace_id, next_number) VALUES ($3::uuid, 2)
				ON CONFLICT (workspace_id) DO UPDATE SET next_number = workspace_sequences.next_number + 1
				RETURNING next_number - 1 AS number
			)
			INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version,
				state_key, tags, assignee_ids, creator_id, created_at, updated_at)
			SELECT $1::uuid,$2,$3,n.number,'task','Query card','software_dev',1,$4,$5::jsonb,$6::jsonb,'test',$7,$7 FROM n`,
			row.taskID, seedTenantID, seedWorkspaceID, row.state, row.tags, row.assignee, row.created)
	}
	t.Cleanup(func() {
		for _, taskID := range []string{first, second} {
			_, _ = store.Exec(context.Background(), `DELETE FROM tasks WHERE id=$1::uuid`, taskID)
		}
	})
	rel := &dtask.TaskRelationship{
		ID: id.NewID(), TenantID: seedTenantID, FromTaskID: first, ToTaskID: second,
		TypeKey: dtask.RelRelated, CreatedBy: "test", CreatedAt: now,
	}
	if err := postgres.NewTaskRepo(store).CreateRelationship(ctx, rel); err != nil {
		t.Fatalf("create relationship: %v", err)
	}

	since := now.Add(-3 * time.Hour)
	linked := second
	items, _, err := postgres.NewTaskRepo(store).List(ctx, seedTenantID, dtask.Filter{
		WorkspaceID:        seedWorkspaceID,
		StateKeys:          []string{"backlog"},
		ExcludeStateKeys:   []string{"done"},
		Tags:               []string{"keep"},
		ExcludeTags:        []string{"drop"},
		AssigneeIDs:        []string{"u1"},
		ExcludeAssigneeIDs: []string{"u2"},
		CreatedAfter:       &since,
		LinkedTaskID:       &linked,
	}, pagination.PageRequest{Limit: 10})
	if err != nil {
		t.Fatalf("filtered list: %v", err)
	}
	if len(items) != 1 || items[0].ID != first {
		t.Errorf("filtered list = %+v, want only the first card", items)
	}
}
