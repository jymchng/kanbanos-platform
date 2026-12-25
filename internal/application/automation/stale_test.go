package automation_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
)

func staleDef(key string, enabled bool, threshold string) dautomation.Definition {
	return dautomation.Definition{
		ID:       "auto-" + key,
		TenantID: "t1",
		Key:      key,
		Name:     key,
		Enabled:  enabled,
		Trigger: dautomation.TriggerSpec{
			Type:   dautomation.TriggerTaskStale,
			Config: mustRaw(map[string]string{"threshold": threshold}),
		},
		Actions: []dautomation.Action{
			{Type: dautomation.ActionAddTag, Config: json.RawMessage(`{"tag_key":"stale"}`)},
			{Type: dautomation.ActionCreateComment, Config: json.RawMessage(`{"body":"still here?"}`)},
		},
	}
}

func staleTask(id, state string, enteredAt time.Time, assignees ...string) dautomation.StaleTask {
	return dautomation.StaleTask{
		ID: id, TenantID: "t1", BoardID: "board-1", StateKey: state,
		Title: "Task " + id, TypeKey: "task", AssigneeIDs: assignees, EnteredAt: enteredAt,
	}
}

func newStaleService(defs []dautomation.Definition, tasks []dautomation.StaleTask) (*appautomation.Service, *fakeAutoRepo, *fakeExecutor) {
	repo := &fakeAutoRepo{enabled: defs, staleTasks: tasks}
	exec := &fakeExecutor{}
	return appautomation.NewService(repo, policytest.AllowAll{}, exec), repo, exec
}

func TestStaleRuleFiresOnThresholdCrossingAndOnlyOnce(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	svc, repo, exec := newStaleService(
		[]dautomation.Definition{staleDef("stale", true, "24h")},
		[]dautomation.StaleTask{
			staleTask("task-old", "ready", now.Add(-25*time.Hour), "alice"),
			staleTask("task-boundary", "ready", now.Add(-24*time.Hour), "bob"),
			staleTask("task-young", "ready", now.Add(-23*time.Hour), "carol"),
		},
	)

	fired, err := svc.ScanStale(context.Background(), now)
	if err != nil {
		t.Fatalf("ScanStale: %v", err)
	}
	// At or past the threshold fires; younger cards do not.
	if fired != 2 {
		t.Errorf("fired = %d, want 2", fired)
	}
	if len(exec.calls) != 4 || len(repo.runOrder) != 2 {
		t.Fatalf("actions=%d runs=%d, want 4 and 2", len(exec.calls), len(repo.runOrder))
	}
	if exec.lastEvt.ActorID != "bob" {
		t.Errorf("stale event actor = %q, want the assignee bob", exec.lastEvt.ActorID)
	}

	// A second scan of the same state entries must not fire again.
	fired, err = svc.ScanStale(context.Background(), now.Add(time.Minute))
	if err != nil {
		t.Fatalf("second ScanStale: %v", err)
	}
	if fired != 0 || len(repo.runOrder) != 2 || len(exec.calls) != 4 {
		t.Errorf("second scan fired=%d runs=%d actions=%d, want 0/2/4", fired, len(repo.runOrder), len(exec.calls))
	}

	// A new state entry (different entered_at) starts a new aging period.
	repo.staleTasks[0].EnteredAt = now.Add(-30 * time.Hour)
	fired, err = svc.ScanStale(context.Background(), now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("third ScanStale: %v", err)
	}
	if fired != 1 || len(repo.runOrder) != 3 {
		t.Errorf("re-entry fired=%d runs=%d, want 1 and 3", fired, len(repo.runOrder))
	}
}

func TestStaleRuleDisabledDoesNotFire(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	svc, repo, exec := newStaleService(
		[]dautomation.Definition{staleDef("disabled", false, "1h")},
		[]dautomation.StaleTask{staleTask("task-old", "ready", now.Add(-25*time.Hour))},
	)

	fired, err := svc.ScanStale(context.Background(), now)
	if err != nil {
		t.Fatalf("ScanStale: %v", err)
	}
	if fired != 0 || len(repo.runOrder) != 0 || len(exec.calls) != 0 {
		t.Errorf("disabled rule fired=%d runs=%d actions=%d, want all zero", fired, len(repo.runOrder), len(exec.calls))
	}
}

func TestStaleRuleDryRunDoesNotActOrRecord(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	svc, repo, exec := newStaleService(
		[]dautomation.Definition{staleDef("stale", true, "24h")},
		[]dautomation.StaleTask{
			staleTask("task-old", "ready", now.Add(-25*time.Hour), "alice"),
			staleTask("task-young", "ready", now.Add(-1*time.Hour)),
		},
	)

	preview, err := svc.DryRunStale(context.Background(), "t1", "auto-stale", now)
	if err != nil {
		t.Fatalf("DryRunStale: %v", err)
	}
	if len(preview.Matches) != 1 || preview.Matches[0].TaskID != "task-old" {
		t.Fatalf("matches = %+v, want task-old", preview.Matches)
	}
	if preview.Matches[0].AlreadyFired {
		t.Error("nothing has run yet, AlreadyFired must be false")
	}
	if len(preview.Matches[0].Actions) != 2 {
		t.Errorf("planned actions = %v, want 2", preview.Matches[0].Actions)
	}
	if len(repo.runOrder) != 1 || len(exec.calls) != 0 {
		t.Errorf("dry run recorded runs=%d actions=%d, want 1 dry run and no actions", len(repo.runOrder), len(exec.calls))
	}
	dry := repo.runs[repo.runOrder[0]]
	if !dry.DryRun || dry.Status != "dry_run" || len(dry.ActionResults) != 2 {
		t.Errorf("dry run = %+v, want dry_run status with 2 planned action results", dry)
	}

	// After a real scan the preview reports the entry as already fired.
	if _, err := svc.ScanStale(context.Background(), now); err != nil {
		t.Fatalf("ScanStale: %v", err)
	}
	preview, err = svc.DryRunStale(context.Background(), "t1", "auto-stale", now)
	if err != nil {
		t.Fatalf("second DryRunStale: %v", err)
	}
	if !preview.Matches[0].AlreadyFired {
		t.Error("AlreadyFired must be true after the rule ran")
	}
}

// A rule that starts to match a large backlog acts on at most 100 cards per
// scan and reaches the rest, oldest first, in later scans.
func TestStaleScanIsBoundedPerRule(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var tasks []dautomation.StaleTask
	for i := range 250 {
		tasks = append(tasks, staleTask(fmt.Sprintf("task-%03d", i), "ready", now.Add(-48*time.Hour)))
	}
	svc, repo, _ := newStaleService([]dautomation.Definition{staleDef("stale", true, "24h")}, tasks)
	for scan, want := range []int{100, 100, 50, 0} {
		fired, err := svc.ScanStale(context.Background(), now)
		if err != nil {
			t.Fatal(err)
		}
		if fired != want {
			t.Errorf("scan %d fired %d cards, want %d", scan+1, fired, want)
		}
	}
	if len(repo.runOrder) != 250 {
		t.Errorf("runs = %d, want 250", len(repo.runOrder))
	}
}
