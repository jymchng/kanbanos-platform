package task_test

import (
	"context"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
)

func worklogCtx() context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "u1", TenantID: "t1", Type: appctx.ActorHuman,
	})
}

func TestWorklogTotalsAndEditDelete(t *testing.T) {
	f := newTaskFixture()
	estimate := 120
	f.repo.created = []*dtask.Task{{ID: "task-1", TenantID: "t1", Number: 1, Title: "Card", EstimateMinutes: &estimate}}

	first, err := f.svc.CreateWorklog(worklogCtx(), "t1", "task-1", apptask.WorklogInput{WorkDate: "2026-01-02", Minutes: 30, Note: "first"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := f.svc.CreateWorklog(worklogCtx(), "t1", "task-1", apptask.WorklogInput{WorkDate: "2026-01-01", Minutes: 45}); err != nil {
		t.Fatalf("create second: %v", err)
	}

	page, err := f.svc.ListWorklogs(worklogCtx(), "t1", "task-1", dtask.WorklogFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if page.Summary.SpentMinutes != 75 || page.Summary.EstimateMinutes != 120 || page.Summary.RemainingMinutes != 45 {
		t.Errorf("summary = %+v, want 120 estimate, 75 spent, 45 remaining", page.Summary)
	}
	if len(page.Summary.ByDay) != 2 || page.Summary.ByDay[0].Date != "2026-01-01" || page.Summary.ByDay[0].Minutes != 45 {
		t.Errorf("by day = %+v, want oldest day first", page.Summary.ByDay)
	}

	updated, err := f.svc.UpdateWorklog(worklogCtx(), "t1", "task-1", first.ID, apptask.WorklogInput{WorkDate: "2026-01-03", Minutes: 60, Note: "edited"})
	if err != nil || updated.Minutes != 60 || updated.Note != "edited" {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	if err := f.svc.DeleteWorklog(worklogCtx(), "t1", "task-1", first.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	page, _ = f.svc.ListWorklogs(worklogCtx(), "t1", "task-1", dtask.WorklogFilter{})
	if page.Summary.SpentMinutes != 45 {
		t.Errorf("spent after delete = %d, want 45", page.Summary.SpentMinutes)
	}

	if _, err := f.svc.RollupWorklogs(worklogCtx(), "t1", "w1", "b1", nil, nil); err != nil {
		t.Fatalf("rollup: %v", err)
	}
}

func TestWorklogValidation(t *testing.T) {
	f := newTaskFixture()
	f.repo.created = []*dtask.Task{{ID: "task-1", TenantID: "t1", Number: 1}}
	for _, in := range []apptask.WorklogInput{
		{WorkDate: "01/02/2026", Minutes: 30},
		{WorkDate: "2026-01-02", Minutes: 0},
		{WorkDate: "2026-01-02", Minutes: 1441},
	} {
		if _, err := f.svc.CreateWorklog(worklogCtx(), "t1", "task-1", in); err == nil {
			t.Errorf("input %+v must be rejected", in)
		}
	}
}
