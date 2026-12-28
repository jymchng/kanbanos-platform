package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
)

// digestAlerts queues alerts for real and then calls after, which can fail the
// queueing when part of it is already written.
type digestAlerts struct {
	next  appautomation.AlertDispatcher
	after func(dautomation.Alert) error
}

func (d digestAlerts) DispatchAutomationAlert(ctx context.Context, alert dautomation.Alert) error {
	if err := d.next.DispatchAutomationAlert(ctx, alert); err != nil {
		return err
	}
	return d.after(alert)
}

// noAlerts fails before anything is written.
type noAlerts struct{}

func (noAlerts) DispatchAutomationAlert(context.Context, dautomation.Alert) error {
	return errors.New("sending failed")
}

type failingAction struct{}

func (failingAction) Execute(context.Context, *dautomation.Definition, dautomation.Action, devent.Event) error {
	return errors.New("the action does not work")
}

func digestService(store *postgres.Store, after func(dautomation.Alert) error) *appautomation.Service {
	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	notifications := appnotification.NewService(postgres.NewNotificationRepo(store), policies)
	return appautomation.NewService(postgres.NewAutomationRepo(store), policies, failingAction{}).
		WithAlerts(digestAlerts{next: notifications, after: after})
}

func sendingWorks(dautomation.Alert) error { return nil }

const hourlyDigest = `{"alert_channels":["in_app"],"alert_after_failures":1,"alert_digest":"hourly"}`

// pendingDigest is a rule with three alerts that wait for a digest.
func pendingDigest(ctx context.Context, t *testing.T, store *postgres.Store, tenantID, recipient string) string {
	t.Helper()
	rule := fixtureAutomation(ctx, t, store, tenantID)
	mustExec(ctx, t, store, `UPDATE automation_definitions SET enabled=true, created_by=$2, execution_policy=$3::jsonb WHERE id=$1`, rule, recipient, hourlyDigest)
	mustExec(ctx, t, store, `INSERT INTO automation_alert_state (id, tenant_id, automation_id, status, consecutive_failures, pending_alerts, opened_at, updated_at)
		VALUES ($1,$2,$3,'open',3,3,now(),now())`, id.NewID(), tenantID, rule)
	cleanDigests(t, store, rule)
	return rule
}

func cleanDigests(t *testing.T, store *postgres.Store, rule string) {
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM notifications WHERE resource_id=$1`, rule)
	})
}

// digestsOf returns the titles of the rule's queued digests, and how many the
// alert history lists.
func digestsOf(ctx context.Context, t *testing.T, store *postgres.Store, rule string) string {
	t.Helper()
	return scalar[string](ctx, t, store, `SELECT concat(
		(SELECT string_agg(split_part(alert->>'title', ' for ', 1), ', ') FROM automation_alert_deliveries WHERE automation_id=$1::uuid),
		'; history ', (SELECT count(*) FROM automation_alert_history WHERE automation_id=$1::uuid AND kind='digest'),
		'; pending ', (SELECT pending_alerts FROM automation_alert_state WHERE automation_id=$1::uuid))`, rule)
}

func TestDigestThatCannotBeSentIsSentLater(t *testing.T) {
	ctx, store := requireDatabase(t)
	broken := pendingDigest(ctx, t, store, seedTenantID, seedAdminID)
	healthy := pendingDigest(ctx, t, store, otherTenantID, otherAdminID)
	mustExec(ctx, t, store, `UPDATE automation_alert_state SET updated_at=now()-interval '1 hour' WHERE automation_id=$1`, broken) // goes first

	failing := digestService(store, func(alert dautomation.Alert) error {
		if alert.AutomationID == broken {
			return errors.New("sending failed")
		}
		return nil
	})
	_, err := failing.FlushDigests(ctx, time.Now().UTC())
	if err == nil || !strings.Contains(err.Error(), broken) {
		t.Errorf("error = %v, want one that names automation %s", err, broken)
	}
	if got := digestsOf(ctx, t, store, broken); got != "; history 0; pending 3" {
		t.Errorf("after the failure: %q, want nothing sent and the alerts kept", got)
	}
	if got := digestsOf(ctx, t, store, healthy); got != "3 alert(s); history 1; pending 0" {
		t.Errorf("other automation: %q, want its digest sent", got)
	}

	for range 2 { // the second run has nothing left to send
		if _, err := digestService(store, sendingWorks).FlushDigests(ctx, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	if got := digestsOf(ctx, t, store, broken); got != "3 alert(s); history 1; pending 0" {
		t.Errorf("after the retry: %q, want one digest with the three alerts", got)
	}
}

// A failed rule sends a due digest itself, while its event is handled.
func TestDigestThatFailsDuringAnEventIsSentLater(t *testing.T) {
	ctx, store := requireDatabase(t)
	mustExec(ctx, t, store, `UPDATE domain_events SET published_at=now() WHERE published_at IS NULL`)
	_, tasks := fixtureBoard(t, ctx, store, 1)
	title := id.NewID()
	rule := assignmentRule(ctx, t, store, title, `{"type":"create_comment","config":{"body":"x"}}`)
	mustExec(ctx, t, store, `UPDATE automation_definitions SET created_by=$2, execution_policy=$3::jsonb WHERE id=$1`, rule, seedAdminID, hourlyDigest)
	cleanDigests(t, store, rule)
	evt := assignment(ctx, t, store, tasks[0], title, seedHumanID)

	failing := digestService(store, sendingWorks).WithAlerts(noAlerts{})
	got, err := store.ConsumeNext(ctx, nil, func(ctx context.Context, evt devent.Event) error {
		if err := failing.HandleEvent(ctx, evt); err != nil {
			t.Error(err)
		}
		return nil
	})
	if err != nil || got == nil || got.ID != evt.ID {
		t.Fatalf("ConsumeNext = %v, %v", got, err)
	}
	if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM automation_runs WHERE automation_id=$1 AND status='failed'`, rule); n != 1 {
		t.Errorf("failed runs = %d, want 1", n)
	}
	if got := digestsOf(ctx, t, store, rule); got != "; history 0; pending 1" {
		t.Errorf("after the event: %q, want the alert kept", got)
	}
	if _, err := digestService(store, sendingWorks).FlushDigests(ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if got := digestsOf(ctx, t, store, rule); got != "1 alert(s); history 1; pending 0" {
		t.Errorf("after the retry: %q, want one digest with the alert", got)
	}
}

// Two workers flush at the same time, and an alert arrives meanwhile.
func TestTwoWorkersSendOneDigest(t *testing.T) {
	ctx, store := requireDatabase(t)
	_, second := requireDatabase(t)
	rule := pendingDigest(ctx, t, store, seedTenantID, seedAdminID)

	sending, resume := make(chan struct{}), make(chan struct{})
	first := digestService(store, func(alert dautomation.Alert) error {
		if alert.AutomationID == rule {
			close(sending)
			<-resume
		}
		return nil
	})
	ended := make(chan error, 3)
	go func() { _, err := first.FlushDigests(ctx, time.Now().UTC()); ended <- err }()
	select {
	case <-sending:
	case err := <-ended:
		t.Fatalf("the first worker sent nothing: %v", err)
	}
	go func() {
		_, err := digestService(second, sendingWorks).FlushDigests(ctx, time.Now().UTC())
		ended <- err
	}()
	go func() {
		pending, err := postgres.NewAutomationRepo(second).IncrementPendingAlert(ctx, rule)
		if err == nil && pending != 1 {
			err = fmt.Errorf("pending alerts = %d, want 1: the digest took the others", pending)
		}
		ended <- err
	}()
	time.Sleep(500 * time.Millisecond) // both reach the row that the first worker holds
	close(resume)
	for range 3 {
		if err := <-ended; err != nil {
			t.Error(err)
		}
	}
	if got := digestsOf(ctx, t, store, rule); got != "3 alert(s); history 1; pending 1" {
		t.Errorf("got %q, want one digest with three alerts and the new alert kept", got)
	}
	// The kept alert goes into the digest of the next hour.
	if _, err := digestService(second, sendingWorks).FlushDigests(ctx, time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM automation_alert_deliveries WHERE automation_id=$1 AND alert->>'title' LIKE '1 alert(s)%'`, rule); n != 1 {
		t.Errorf("digests with the kept alert = %d, want 1", n)
	}
}
