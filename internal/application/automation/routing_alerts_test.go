package automation_test

import (
	"context"
	"testing"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
)

func TestAlertRoutingUsesTaskAttributes(t *testing.T) {
	special := "a1000000-0000-4000-8000-000000000002"
	fallback := "a1000000-0000-4000-8000-000000000003"
	repo := &fakeAutoRepo{
		enabled: []dautomation.Definition{alertDef(dautomation.ExecutionPolicy{
			AlertChannels:           []string{"in_app"},
			AlertAfterFailures:      1,
			AlertFallbackRecipients: []string{fallback},
			AlertRouting: []dautomation.AlertRoute{
				{Priorities: []string{"critical"}, Recipients: []string{special}},
			},
		})},
		claimOK:     true,
		taskContext: &dautomation.AlertTaskContext{TaskID: "task-1", Priority: "critical", TypeKey: "bug"},
	}
	exec := &fakeExecutor{failOn: map[dautomation.ActionType]string{dautomation.ActionAddTag: "down"}}
	dispatcher := &fakeAlertDispatcher{}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, exec).WithAlerts(dispatcher)

	if err := svc.HandleEvent(context.Background(), transitionEvent(`{"to_state":"done"}`)); err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}
	if len(dispatcher.alerts) != 1 || dispatcher.alerts[0].Recipients[0] != special {
		t.Fatalf("routed alert = %+v, want recipient %s", dispatcher.alerts, special)
	}
	if len(repo.alertHistory) != 1 || repo.alertHistory[0].Recipients[0] != special {
		t.Errorf("history recipients = %+v", repo.alertHistory)
	}

	repo.taskContext.Priority = "low"
	if err := svc.HandleEvent(context.Background(), transitionEvent(`{"to_state":"done"}`)); err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}
	if len(dispatcher.alerts) != 2 || dispatcher.alerts[1].Recipients[0] != fallback {
		t.Errorf("fallback alert = %+v, want recipient %s", dispatcher.alerts, fallback)
	}
}
