package integration

import (
	"testing"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

// TestTaskNeedsAWorkspaceOfTheTenant expects the same answer for a workspace
// of another tenant and for one that does not exist, and no number taken.
func TestTaskNeedsAWorkspaceOfTheTenant(t *testing.T) {
	ctx, store := requireDatabase(t)
	next := func() int64 {
		return scalar[int64](ctx, t, store,
			`SELECT COALESCE((SELECT next_number FROM workspace_sequences WHERE workspace_id=$1), 1)`, seedWorkspaceID)
	}
	before := next()
	for name, workspaceID := range map[string]string{"another tenant's": seedWorkspaceID, "unknown": id.NewID()} {
		task := &dtask.Task{ID: id.NewID(), TenantID: otherTenantID, WorkspaceID: workspaceID, Title: "Fixture"}
		if err := postgres.NewTaskRepo(store).Create(ctx, task); !apperrors.Is(err, apperrors.CodeValidation) {
			t.Errorf("%s workspace: err = %v, want a validation error", name, err)
		}
	}
	if after := next(); after != before {
		t.Errorf("next card number = %d, want %d", after, before)
	}
}
