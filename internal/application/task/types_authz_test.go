package task_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kanbanos/platform/internal/application/policy/policytest"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

type countingTypeRepo struct {
	apptask.TaskTypeRepository
	writes int
}

func (r *countingTypeRepo) Upsert(context.Context, *dtask.TaskType) error {
	r.writes++
	return nil
}

func TestTaskTypeUpsertNeedsConfigure(t *testing.T) {
	repo := &countingTypeRepo{}
	svc := apptask.NewTaskTypeService(repo, policytest.New(nil))
	in := apptask.TaskTypeInput{Key: "bug", Name: "Bug"}
	for _, who := range []string{"viewer", "member", "agent_worker", "tenant_admin@n1"} {
		if _, err := svc.Upsert(policytest.Context(who), "t1", in); !apperrors.Is(err, apperrors.CodeForbidden) {
			t.Errorf("%s: err = %v, want forbidden", who, err)
		}
	}
	if repo.writes != 0 {
		t.Fatalf("refused calls wrote %d times", repo.writes)
	}
	if _, err := svc.Upsert(policytest.Context("tenant_admin"), "t1", in); err != nil {
		t.Errorf("tenant_admin: %v", err)
	}
	// The publication hook runs after Publish was authorized.
	if err := svc.UpsertMaterialized(context.Background(), "t1", "bug", json.RawMessage(`{"key":"bug","name":"Bug"}`)); err != nil {
		t.Errorf("publication hook: %v", err)
	}
	if repo.writes != 2 {
		t.Errorf("writes = %d, want 2", repo.writes)
	}
}
