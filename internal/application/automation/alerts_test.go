package automation_test

import (
	"context"
	"testing"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
)

type fakeAlertDispatcher struct {
	alerts []dautomation.Alert
}

func (f *fakeAlertDispatcher) DispatchAutomationAlert(_ context.Context, alert dautomation.Alert) error {
	f.alerts = append(f.alerts, alert)
	return nil
}

func alertDef(policy dautomation.ExecutionPolicy) dautomation.Definition {
	def := retryDef()
	def.ID = "auto-alert"
	def.Key = "alert-rule"
	def.Name = "Alert rule"
	def.Policy = policy
	def.CreatedBy = "a1000000-0000-4000-8000-000000000001"
	workspace := "b0000000-0000-4000-8000-000000000001"
	def.WorkspaceID = &workspace
	return def
}

func TestFailureAlertThresholdCooldownAndRecovery(t *testing.T) {
	repo := &fakeAutoRepo{
		enabled: []dautomation.Definition{alertDef(dautomation.ExecutionPolicy{
			AlertChannels: []string{"in_app"}, AlertAfterFailures: 2, AlertCooldown: "1h",
		})},
		claimOK: true,
	}
	exec := &fakeExecutor{failOn: map[dautomation.ActionType]string{dautomation.ActionAddTag: "tag service down"}}
	dispatcher := &fakeAlertDispatcher{}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, exec).WithAlerts(dispatcher)
	ctx := context.Background()
	fire := func() {
		t.Helper()
		if err := svc.HandleEvent(ctx, transitionEvent(`{"to_state":"done"}`)); err != nil {
			t.Fatalf("HandleEvent: %v", err)
		}
	}

	// First failure: below the threshold.
	fire()
	if len(dispatcher.alerts) != 0 {
		t.Fatalf("alert before threshold: %+v", dispatcher.alerts)
	}

	// Second failure: threshold reached, one alert.
	fire()
	if len(dispatcher.alerts) != 1 {
		t.Fatalf("alerts = %d, want 1", len(dispatcher.alerts))
	}
	alert := dispatcher.alerts[0]
	if alert.Kind != "failed" || alert.ConsecutiveFailures != 2 || alert.Channels[0] != "in_app" {
		t.Errorf("alert = %+v", alert)
	}
	if alert.Link == "" || alert.RunID == "" {
		t.Errorf("alert must carry a run link: %+v", alert)
	}

	// Third failure during the cooldown: the claim is lost, no duplicate.
	repo.claimOK = false
	fire()
	if len(dispatcher.alerts) != 1 {
		t.Fatalf("cooldown alert = %d, want still 1", len(dispatcher.alerts))
	}

	// Recovery resolves the open alert exactly once.
	exec.failOn = nil
	fire()
	if len(dispatcher.alerts) != 2 || dispatcher.alerts[1].Kind != "resolved" {
		t.Fatalf("alerts after recovery = %+v", dispatcher.alerts)
	}
	fire()
	if len(dispatcher.alerts) != 2 {
		t.Errorf("resolved notice repeated: %+v", dispatcher.alerts)
	}
}

func TestDisabledAlertsDoNotDispatch(t *testing.T) {
	repo := &fakeAutoRepo{
		enabled: []dautomation.Definition{alertDef(dautomation.ExecutionPolicy{
			AlertChannels: nil, AlertAfterFailures: 1,
		})},
		claimOK: true,
	}
	exec := &fakeExecutor{failOn: map[dautomation.ActionType]string{dautomation.ActionAddTag: "down"}}
	dispatcher := &fakeAlertDispatcher{}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, exec).WithAlerts(dispatcher)
	ctx := context.Background()

	for range 2 {
		if err := svc.HandleEvent(ctx, transitionEvent(`{"to_state":"done"}`)); err != nil {
			t.Fatalf("HandleEvent: %v", err)
		}
	}
	if len(dispatcher.alerts) != 0 {
		t.Errorf("disabled alerts dispatched %+v", dispatcher.alerts)
	}
	if repo.claimCalls != 0 {
		t.Errorf("claim called %d times for disabled alerts", repo.claimCalls)
	}
}
