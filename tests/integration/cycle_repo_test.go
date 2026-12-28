package integration

import (
	"context"
	"testing"
	"time"

	dcycle "github.com/kanbanos/platform/internal/domain/cycle"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
)

// TestCycleRepoAssignAndMove exercises the cycle SQL against a real database:
// assignment is limited to the cycle's board and rolling forward moves the
// card without touching the task itself.
func TestCycleRepoAssignAndMove(t *testing.T) {
	ctx, store := requireDatabase(t)
	boardID := id.NewID()
	mustExec(ctx, t, store, `
		INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
		VALUES ($1::uuid,$2,$3,$4,'Cycle test board','software_dev','test')`,
		boardID, seedTenantID, seedWorkspaceID, "cycle-"+boardID)
	t.Cleanup(func() {
		clean := context.Background()
		_, _ = store.Exec(clean, `DELETE FROM tasks WHERE board_id=$1::uuid`, boardID)
		_, _ = store.Exec(clean, `DELETE FROM board_definitions WHERE id=$1::uuid`, boardID)
	})

	now := time.Now().UTC().Truncate(time.Second)
	repo := postgres.NewCycleRepo(store)
	c1 := &dcycle.Cycle{
		ID: id.NewID(), TenantID: seedTenantID, BoardID: boardID, Name: "Cycle 1 " + boardID[:8],
		StartsAt: now, EndsAt: now.Add(7 * 24 * time.Hour), Status: dcycle.StatusActive,
		CreatedAt: now, UpdatedAt: now,
	}
	c2 := &dcycle.Cycle{
		ID: id.NewID(), TenantID: seedTenantID, BoardID: boardID, Name: "Cycle 2 " + boardID[:8],
		StartsAt: now.Add(7 * 24 * time.Hour), EndsAt: now.Add(14 * 24 * time.Hour), Status: dcycle.StatusPlanned,
		CreatedAt: now, UpdatedAt: now,
	}
	for _, c := range []*dcycle.Cycle{c1, c2} {
		if err := repo.Create(ctx, c); err != nil {
			t.Fatalf("create cycle: %v", err)
		}
	}

	taskID := id.NewID()
	mustExec(ctx, t, store, `
		WITH n AS (
			INSERT INTO workspace_sequences (workspace_id, next_number) VALUES ($3::uuid, 2)
			ON CONFLICT (workspace_id) DO UPDATE SET next_number = workspace_sequences.next_number + 1
			RETURNING next_number - 1 AS number
		)
		INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id)
		SELECT $1::uuid,$2::uuid,$3::uuid,n.number,'task','Cycle test card','software_dev',1,'backlog','test',$4::uuid FROM n`,
		taskID, seedTenantID, seedWorkspaceID, boardID)

	ok, err := repo.AssignTask(ctx, seedTenantID, c1.ID, taskID)
	if err != nil || !ok {
		t.Fatalf("assign = %v, %v; want true, nil", ok, err)
	}
	tasks, err := repo.ListTasks(ctx, seedTenantID, c1.ID, dpolicy.ReadScope{All: true})
	if err != nil || len(tasks) != 1 || tasks[0].ID != taskID {
		t.Fatalf("cycle 1 tasks = %+v, %v; want the assigned card", tasks, err)
	}

	moved, err := repo.MoveTasks(ctx, seedTenantID, c1.ID, c2.ID, []string{taskID})
	if err != nil || moved != 1 {
		t.Fatalf("move = %d, %v; want 1, nil", moved, err)
	}
	if tasks, _ := repo.ListTasks(ctx, seedTenantID, c1.ID, dpolicy.ReadScope{All: true}); len(tasks) != 0 {
		t.Errorf("cycle 1 still has %+v after the move", tasks)
	}
	if tasks, _ := repo.ListTasks(ctx, seedTenantID, c2.ID, dpolicy.ReadScope{All: true}); len(tasks) != 1 || tasks[0].ID != taskID {
		t.Errorf("cycle 2 tasks = %+v, want the moved card", tasks)
	}

	// A card on another board cannot be assigned to this cycle.
	otherTask := id.NewID()
	mustExec(ctx, t, store, `
		WITH n AS (
			INSERT INTO workspace_sequences (workspace_id, next_number) VALUES ($3::uuid, 2)
			ON CONFLICT (workspace_id) DO UPDATE SET next_number = workspace_sequences.next_number + 1
			RETURNING next_number - 1 AS number
		)
		INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id)
		SELECT $1::uuid,$2::uuid,$3::uuid,n.number,'task','Off-board card','software_dev',1,'backlog','test' FROM n`,
		otherTask, seedTenantID, seedWorkspaceID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM tasks WHERE id=$1::uuid`, otherTask)
	})
	if ok, err := repo.AssignTask(ctx, seedTenantID, c1.ID, otherTask); err != nil || ok {
		t.Errorf("assign off-board card = %v, %v; want false, nil", ok, err)
	}
}
