package automation_test

import (
	"context"
	"testing"
	"time"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

func TestListRunsForwardsFiltersAndPage(t *testing.T) {
	repo := &fakeAutoRepo{}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, &fakeExecutor{})
	dry := true
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	filter := dautomation.RunFilter{
		Status: "failed", Trigger: "task_stale", TaskID: "task-1", DryRun: &dry, From: &from,
	}

	if _, err := svc.ListRuns(context.Background(), "t1", "auto-1", filter, pagination.PageRequest{Limit: 5, Offset: 10}); err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if repo.lastFilter.Status != "failed" || repo.lastFilter.Trigger != "task_stale" ||
		repo.lastFilter.TaskID != "task-1" || repo.lastFilter.DryRun == nil || !*repo.lastFilter.DryRun ||
		repo.lastFilter.From == nil || !repo.lastFilter.From.Equal(from) {
		t.Errorf("filter reaching repo = %+v, want %+v", repo.lastFilter, filter)
	}
	if repo.lastPage.Limit != 5 || repo.lastPage.Offset != 10 {
		t.Errorf("page reaching repo = %+v, want limit 5 offset 10", repo.lastPage)
	}
}
