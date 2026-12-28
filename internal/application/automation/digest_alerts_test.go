package automation_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func TestDigestBatchesAndDedupesWithinWindow(t *testing.T) {
	repo := &fakeAutoRepo{
		enabled: []dautomation.Definition{alertDef(dautomation.ExecutionPolicy{
			AlertChannels: []string{"in_app"}, AlertAfterFailures: 1, AlertDigest: "hourly",
		})},
		digestOK: true, digestCount: 2,
	}
	exec := &fakeExecutor{failOn: map[dautomation.ActionType]string{dautomation.ActionAddTag: "down"}}
	dispatcher := &fakeAlertDispatcher{}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, exec).WithAlerts(dispatcher)
	ctx := context.Background()

	fire := func() {
		t.Helper()
		if err := svc.HandleEvent(ctx, transitionEvent(`{"to_state":"done"}`)); err != nil {
			t.Fatalf("HandleEvent: %v", err)
		}
	}

	fire()
	if len(dispatcher.alerts) != 1 || dispatcher.alerts[0].Kind != "digest" || dispatcher.alerts[0].Count != 2 {
		t.Fatalf("first digest = %+v", dispatcher.alerts)
	}
	fire()
	if len(dispatcher.alerts) != 1 {
		t.Errorf("second failure inside the same window dispatched again: %+v", dispatcher.alerts)
	}
	if repo.digestCalls != 1 {
		t.Errorf("digest claimed %d times, want 1", repo.digestCalls)
	}
}

func TestEscalationFiresOncePerOpenState(t *testing.T) {
	repo := &fakeAutoRepo{
		enabled: []dautomation.Definition{alertDef(dautomation.ExecutionPolicy{
			AlertChannels: []string{"in_app"}, AlertAfterFailures: 1, AlertEscalationAfter: 2,
			AlertEscalationRecipients: []string{"a1000000-0000-4000-8000-000000000002"},
			AlertEscalationWebhook:    true,
		})},
		claimOK: false, escalationOK: true,
	}
	exec := &fakeExecutor{failOn: map[dautomation.ActionType]string{dautomation.ActionAddTag: "down"}}
	dispatcher := &fakeAlertDispatcher{}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, exec).WithAlerts(dispatcher)
	ctx := context.Background()
	fire := func() {
		t.Helper()
		if err := svc.HandleEvent(ctx, transitionEvent(`{"to_state":"done"}`)); err != nil {
			t.Fatalf("HandleEvent: %v", err)
		}
	}

	fire()
	if len(dispatcher.alerts) != 0 {
		t.Fatalf("escalated before the threshold: %+v", dispatcher.alerts)
	}
	fire()
	if len(dispatcher.alerts) != 1 || dispatcher.alerts[0].Kind != "escalated" {
		t.Fatalf("alerts = %+v, want one escalation", dispatcher.alerts)
	}
	escalated := dispatcher.alerts[0]
	if escalated.Channels[len(escalated.Channels)-1] != "webhook" {
		t.Errorf("escalation channels = %v, want webhook added", escalated.Channels)
	}
	found := false
	for _, recipient := range escalated.Recipients {
		if recipient == "a1000000-0000-4000-8000-000000000002" {
			found = true
		}
	}
	if !found {
		t.Errorf("escalation recipients = %v, want the extra recipient", escalated.Recipients)
	}

	fire()
	if len(dispatcher.alerts) != 1 {
		t.Errorf("escalation repeated before recovery: %+v", dispatcher.alerts)
	}
}

// The notification service holds the queued alert back.
func TestQuietHoursQueueTheAlert(t *testing.T) {
	repo := &fakeAutoRepo{
		enabled: []dautomation.Definition{alertDef(dautomation.ExecutionPolicy{
			AlertChannels: []string{"in_app"}, AlertAfterFailures: 1,
			QuietHours: &dautomation.QuietHours{Start: "00:00", End: "23:59"},
		})},
		claimOK: true,
	}
	exec := &fakeExecutor{failOn: map[dautomation.ActionType]string{dautomation.ActionAddTag: "down"}}
	dispatcher := &fakeAlertDispatcher{}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, exec).WithAlerts(dispatcher)

	if err := svc.HandleEvent(context.Background(), transitionEvent(`{"to_state":"done"}`)); err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}
	if len(dispatcher.alerts) != 1 {
		t.Errorf("queued alerts = %+v, want one", dispatcher.alerts)
	}
	if len(repo.alertHistory) != 1 || repo.alertHistory[0].Suppressed {
		t.Errorf("history = %+v, want one entry that is not suppressed", repo.alertHistory)
	}
	if repo.alertState == nil || repo.alertState.ConsecutiveFailures != 1 {
		t.Errorf("state = %+v, want the failure recorded", repo.alertState)
	}
}

func TestMuteExpiryAllowsNextDispatch(t *testing.T) {
	expired := time.Now().Add(-time.Minute)
	repo := &fakeAutoRepo{
		enabled: []dautomation.Definition{alertDef(dautomation.ExecutionPolicy{
			AlertChannels: []string{"in_app"}, AlertAfterFailures: 1,
		})},
		claimOK: true,
		alertState: &dautomation.AlertState{
			AutomationID: "auto-alert", TenantID: "t1", Status: "open", MutedUntil: &expired,
		},
	}
	exec := &fakeExecutor{failOn: map[dautomation.ActionType]string{dautomation.ActionAddTag: "down"}}
	dispatcher := &fakeAlertDispatcher{}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, exec).WithAlerts(dispatcher)

	if err := svc.HandleEvent(context.Background(), transitionEvent(`{"to_state":"done"}`)); err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}
	if len(dispatcher.alerts) != 1 {
		t.Errorf("expired mute still suppressed: %+v", dispatcher.alerts)
	}
}

func TestFlushDigestsLoadsOnlyPendingStates(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 30, 0, 0, time.UTC)
	last := now.Add(-time.Minute)
	due := alertDef(dautomation.ExecutionPolicy{AlertChannels: []string{"in_app"}, AlertDigest: "hourly"})
	due.ID, due.Key = "auto-due", "due"
	notDue := alertDef(dautomation.ExecutionPolicy{AlertChannels: []string{"in_app"}, AlertDigest: "hourly"})
	notDue.ID, notDue.Key = "auto-not-due", "not-due"
	disabled := alertDef(dautomation.ExecutionPolicy{AlertChannels: []string{"in_app"}, AlertDigest: "hourly"})
	disabled.ID, disabled.Key, disabled.Enabled = "auto-disabled", "disabled", false
	noChannels := alertDef(dautomation.ExecutionPolicy{AlertDigest: "hourly"})
	noChannels.ID, noChannels.Key = "auto-no-channels", "no-channels"

	repo := &fakeAutoRepo{
		enabled:          []dautomation.Definition{due, notDue, disabled, noChannels},
		digestOK:         true,
		digestCount:      3,
		getDefinitionErr: errors.New("definition store unavailable"),
		pendingDigests: []dautomation.AlertState{
			{AutomationID: "auto-due", TenantID: "t1", Status: "open", PendingAlerts: 3},
			{AutomationID: "auto-not-due", TenantID: "t1", Status: "open", PendingAlerts: 1, LastDigestAt: &last},
			{AutomationID: "auto-disabled", TenantID: "t1", Status: "open", PendingAlerts: 2},
			{AutomationID: "auto-no-channels", TenantID: "t1", Status: "open", PendingAlerts: 2},
			{AutomationID: "auto-error", TenantID: "t1", Status: "open", PendingAlerts: 2},
		},
	}
	dispatcher := &fakeAlertDispatcher{}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, &fakeExecutor{}).WithAlerts(dispatcher)

	sent, err := svc.FlushDigests(context.Background(), now)
	if err != nil {
		t.Fatalf("FlushDigests: %v", err)
	}
	if sent != 1 || len(dispatcher.alerts) != 1 || dispatcher.alerts[0].Kind != "digest" {
		t.Fatalf("sent=%d alerts=%+v, want one digest", sent, dispatcher.alerts)
	}
	if dispatcher.alerts[0].Count != 3 {
		t.Errorf("digest count = %d, want 3", dispatcher.alerts[0].Count)
	}
	if repo.listPendingCalls != 1 {
		t.Errorf("pending state query calls = %d, want 1", repo.listPendingCalls)
	}
	if repo.digestCalls != 1 {
		t.Errorf("digest claims = %d, want only the due state", repo.digestCalls)
	}
	// One definition load per pending state, including the ones skipped for
	// being disabled, channel-less or unreadable.
	if repo.getDefinitionCalls != len(repo.pendingDigests) {
		t.Errorf("definition loads = %d, want %d", repo.getDefinitionCalls, len(repo.pendingDigests))
	}
}

func TestFlushDigestsContinuesUnlessTheDatabaseIsBusy(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		err    error
		claims int
	}{
		{"one digest fails", errors.New("sending failed"), 2},
		{"no free database connection", apperrors.Unavailable("busy"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeAutoRepo{digestOK: true, digestErr: tc.err}
			for _, id := range []string{"auto-1", "auto-2"} {
				def := alertDef(dautomation.ExecutionPolicy{AlertChannels: []string{"in_app"}, AlertDigest: "hourly"})
				def.ID = id
				repo.enabled = append(repo.enabled, def)
				repo.pendingDigests = append(repo.pendingDigests, dautomation.AlertState{AutomationID: id, TenantID: "t1", Status: "open", PendingAlerts: 2})
			}
			svc := appautomation.NewService(repo, policytest.AllowAll{}, &fakeExecutor{}).WithAlerts(&fakeAlertDispatcher{})

			sent, err := svc.FlushDigests(context.Background(), now)
			if !errors.Is(err, tc.err) || !strings.Contains(err.Error(), "auto-1") {
				t.Errorf("err = %v, want %v with the automation's id", err, tc.err)
			}
			if sent != 0 || repo.digestCalls != tc.claims {
				t.Errorf("sent = %d, claims = %d; want 0 and %d", sent, repo.digestCalls, tc.claims)
			}
		})
	}
}
