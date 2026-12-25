package automation_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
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

// Cards that a condition skips do not hold back the cards behind them, and the
// number of queries grows only with the order of magnitude of what is skipped.
func TestStaleConditionsDoNotBlockLaterCards(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var tasks []dautomation.StaleTask
	for i := range 1300 {
		state := "backlog"
		if i >= 1150 {
			state = "ready"
		}
		tasks = append(tasks, staleTask(fmt.Sprintf("task-%04d", i), state, now.Add(-48*time.Hour)))
	}
	def := staleDef("stale", true, "24h")
	def.Conditions = []dautomation.Condition{{Type: "state_in", Value: json.RawMessage(`["ready"]`)}}
	svc, repo, exec := newStaleService([]dautomation.Definition{def}, tasks)
	for scan, want := range []int{100, 50, 0} {
		repo.staleLimits = nil
		fired, err := svc.ScanStale(context.Background(), now)
		if err != nil || fired != want {
			t.Errorf("scan %d fired %d cards, %v, want %d", scan+1, fired, err, want)
		}
		if want := []int{100, 1000, 10000}; !slices.Equal(repo.staleLimits, want) {
			t.Errorf("scan %d asked for %v cards, want %v", scan+1, repo.staleLimits, want)
		}
		if scan == 0 && exec.lastEvt.AggregateID != "task-1249" {
			t.Errorf("the 100th card is %s, want task-1249", exec.lastEvt.AggregateID)
		}
	}
}

// A preview records and lists at most 100 cards and says that it was cut off.
func TestStaleDryRunIsBounded(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	for cards, truncated := range map[int]bool{100: false, 101: true} {
		var tasks []dautomation.StaleTask
		for i := range cards {
			tasks = append(tasks, staleTask(fmt.Sprintf("task-%03d", i), "ready", now.Add(-48*time.Hour)))
		}
		svc, repo, _ := newStaleService([]dautomation.Definition{staleDef("stale", true, "24h")}, tasks)
		preview, err := svc.DryRunStale(context.Background(), "t1", "auto-stale", now)
		if err != nil {
			t.Fatal(err)
		}
		if len(preview.Matches) != 100 || len(repo.runOrder) != 100 || preview.Truncated != truncated {
			t.Errorf("%d cards: %d matches, %d runs, truncated = %v; want 100, 100, %v",
				cards, len(preview.Matches), len(repo.runOrder), preview.Truncated, truncated)
		}
		if preview.Total != cards || preview.Pending != cards {
			t.Errorf("total = %d, pending = %d, want %d", preview.Total, preview.Pending, cards)
		}
		// Cards that were handled count, but are listed last.
		if _, err := svc.ScanStale(context.Background(), now); err != nil {
			t.Fatal(err)
		}
		preview, err = svc.DryRunStale(context.Background(), "t1", "auto-stale", now)
		if err != nil {
			t.Fatal(err)
		}
		if preview.Total != cards || preview.Pending != cards-100 || preview.Matches[0].AlreadyFired == truncated {
			t.Errorf("after a scan: total = %d, pending = %d, first = %+v", preview.Total, preview.Pending, preview.Matches[0])
		}
	}
}

// A rule that cannot run, and a card whose run cannot be recorded, do not stop
// the others; the error names them.
func TestStaleScanGoesOnAfterAnError(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	badBoard := staleDef("bad-board", true, "24h")
	badBoard.Trigger.Config = json.RawMessage(`{"board_id":"main"}`)
	svc, repo, _ := newStaleService(
		[]dautomation.Definition{staleDef("bad-threshold", true, "3 days"), badBoard, staleDef("good", true, "24h")},
		[]dautomation.StaleTask{
			staleTask("task-1", "ready", now.Add(-50*time.Hour)),
			staleTask("task-2", "ready", now.Add(-49*time.Hour)),
			staleTask("task-3", "ready", now.Add(-48*time.Hour)),
		},
	)
	repo.createRunErr = func(run *dautomation.Run) error {
		if run.TaskID == "task-2" {
			return errors.New("not recorded")
		}
		return nil
	}
	fired, err := svc.ScanStale(context.Background(), now)
	if fired != 2 || len(repo.runOrder) != 2 {
		t.Errorf("fired = %d, runs = %d, want 2 and 2", fired, len(repo.runOrder))
	}
	for _, want := range []string{"auto-bad-threshold", "auto-bad-board", "auto-good", "task-2"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v does not name %s", err, want)
		}
	}
}

// Like event and due-date rules, a stale rule stops at max_runs_per_hour.
func TestStaleScanKeepsTheHourlyLimit(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	def := staleDef("stale", true, "24h")
	def.Policy.MaxRunsPerHour = 3
	svc, repo, _ := newStaleService([]dautomation.Definition{def},
		[]dautomation.StaleTask{staleTask("task-1", "ready", now.Add(-48*time.Hour))})
	for _, tc := range []struct{ earlier, fired int }{{3, 0}, {2, 1}} {
		repo.runsSince = tc.earlier
		fired, err := svc.ScanStale(context.Background(), now)
		if err != nil || fired != tc.fired {
			t.Errorf("after %d runs: fired = %d, %v, want %d", tc.earlier, fired, err, tc.fired)
		}
	}
}
