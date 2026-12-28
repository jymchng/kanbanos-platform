package integration

import (
	"context"
	"sync"
	"testing"
	"time"

	appnotification "github.com/kanbanos/platform/internal/application/notification"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
)

const (
	// The seed gives Bob a notification rule without due-date reminders, and
	// Carol no rule at all.
	seedBobID   = "a1000000-0000-4000-8000-000000000002"
	seedCarolID = "a1000000-0000-4000-8000-000000000003"
)

type reminderFixture struct {
	t     *testing.T
	ctx   context.Context
	store *postgres.Store
	repo  *postgres.NotificationRepo
	svc   *appnotification.Service
}

func newReminderFixture(t *testing.T) *reminderFixture {
	ctx, store := requireDatabase(t)
	repo := postgres.NewNotificationRepo(store)
	return &reminderFixture{t: t, ctx: ctx, store: store, repo: repo, svc: appnotification.NewService(repo, policytest.AllowAll{},
		appnotification.WithCards(postgres.NewTaskRepo(store)),
		appnotification.WithEmailConfig(appnotification.EmailConfig{Host: "smtp.test", From: "k@example.test"}),
		appnotification.WithEmailResolver(func(context.Context, string, string) (string, error) { return "a@example.test", nil }))}
}

// card creates a card due in 2 hours and assigned to the seeded human.
func (f *reminderFixture) card() string {
	f.t.Helper()
	_, tasks := fixtureBoard(f.t, f.ctx, f.store, 1)
	f.set(tasks[0], `due_date = now() + interval '2 hours', assignee_ids = jsonb_build_array('`+seedHumanID+`')`)
	return tasks[0]
}

func (f *reminderFixture) set(taskID, assignments string) {
	f.t.Helper()
	mustExec(f.ctx, f.t, f.store, `UPDATE tasks SET `+assignments+` WHERE id=$1`, taskID)
}

// scan runs the worker's scan as often as it runs in three minutes.
func (f *reminderFixture) scan() {
	f.t.Helper()
	for range 3 {
		if err := f.svc.SendDueReminders(f.ctx, time.Now(), f.store.InTx); err != nil {
			f.t.Fatalf("scan: %v", err)
		}
	}
}

func (f *reminderFixture) want(taskID string, reminders int) {
	f.t.Helper()
	if got := scalar[int](f.ctx, f.t, f.store, `SELECT count(*)::int FROM notifications
		WHERE resource_type='task' AND resource_id=$1 AND type='task.due_date_approaching'`, taskID); got != reminders {
		f.t.Errorf("reminders = %d, want %d", got, reminders)
	}
}

func TestDueReminderIsSentOncePerAssigneeAndDueDate(t *testing.T) {
	f := newReminderFixture(t)
	task := f.card()
	f.scan()
	f.want(task, 1)
	if got := scalar[bool](f.ctx, t, f.store, `SELECT n.title = '#' || t.number || ' ' || t.title || ' is due soon'
		FROM notifications n JOIN tasks t ON t.id = n.resource_id::uuid WHERE t.id=$1`, task); !got {
		t.Error("the reminder does not name its card")
	}

	f.set(task, `assignee_ids = jsonb_build_array('`+seedHumanID+`','`+seedCarolID+`','`+seedCarolID+`')`)
	f.scan()
	f.want(task, 2)

	f.set(task, `due_date = due_date + interval '1 hour'`)
	f.scan()
	f.want(task, 4)

	// Read or not, a reminder is not repeated.
	mustExec(f.ctx, t, f.store, `UPDATE notifications SET read=true WHERE resource_id=$1`, task)
	f.scan()
	f.want(task, 4)
}

func TestDueReminderIsSentOnceByConcurrentScans(t *testing.T) {
	f := newReminderFixture(t)
	task := f.card()
	var scans sync.WaitGroup
	for range 8 {
		scans.Go(func() {
			if err := f.svc.SendDueReminders(f.ctx, time.Now(), f.store.InTx); err != nil {
				t.Errorf("scan: %v", err)
			}
		})
	}
	scans.Wait()
	f.want(task, 1)
}

func TestNoDueReminderForClosedOrDistantCards(t *testing.T) {
	for name, change := range map[string]string{
		"completed":  `state_key = 'completed'`,
		"cancelled":  `cancelled_at = now()`,
		"archived":   `archived_at = now()`,
		"later":      `due_date = now() + interval '25 hours'`,
		"overdue":    `due_date = now() - interval '1 minute'`,
		"no date":    `due_date = NULL`,
		"unassigned": `assignee_ids = '[]'`,
		"null list":  `assignee_ids = 'null'`,
		"not an id":  `assignee_ids = '["system"]'`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newReminderFixture(t)
			task := f.card()
			f.set(task, change)
			f.scan()
			f.want(task, 0)
		})
	}
}

func TestDueReminderRespectsPreferencesAndMutes(t *testing.T) {
	emails := func(f *reminderFixture) int {
		return scalar[int](f.ctx, f.t, f.store, `SELECT count(*)::int FROM email_deliveries
			WHERE recipient_id=$1 AND event_type='task.due_date_approaching'`, seedHumanID)
	}
	prefer := func(f *reminderFixture, channel dnotification.Channel, enabled bool) {
		f.t.Helper()
		if err := f.repo.UpsertPreference(f.ctx, seedTenantID, seedHumanID, &dnotification.Preference{
			EventType: dnotification.EventDueApproaching, Channel: channel, Enabled: enabled, UpdatedAt: time.Now()}); err != nil {
			f.t.Fatal(err)
		}
		f.t.Cleanup(func() {
			clean := context.Background()
			_, _ = f.store.Exec(clean, `DELETE FROM notification_preferences WHERE event_type=$1`, dnotification.EventDueApproaching)
			_, _ = f.store.Exec(clean, `DELETE FROM email_deliveries WHERE event_type=$1`, dnotification.EventDueApproaching)
		})
	}
	t.Run("rule for other events only", func(t *testing.T) {
		f := newReminderFixture(t)
		task := f.card()
		f.set(task, `assignee_ids = jsonb_build_array('`+seedBobID+`')`)
		f.scan()
		f.want(task, 0)
	})
	t.Run("in-app off", func(t *testing.T) {
		f := newReminderFixture(t)
		task := f.card()
		prefer(f, dnotification.ChannelInApp, false)
		f.scan()
		f.want(task, 0)
		if n := emails(f); n != 0 {
			t.Errorf("emails = %d, want 0 without an opt-in", n)
		}
	})
	t.Run("email only is sent once", func(t *testing.T) {
		f := newReminderFixture(t)
		task := f.card()
		prefer(f, dnotification.ChannelInApp, false)
		prefer(f, dnotification.ChannelEmail, true)
		f.scan()
		f.want(task, 0)
		if n := emails(f); n != 1 {
			t.Errorf("emails = %d, want 1", n)
		}
	})
	t.Run("muted card, then unmuted", func(t *testing.T) {
		f := newReminderFixture(t)
		task := f.card()
		mute := &dnotification.Mute{ID: id.NewID(), TenantID: seedTenantID, OwnerID: seedHumanID,
			ResourceType: "task", ResourceID: task, CreatedAt: time.Now()}
		if err := f.repo.UpsertMute(f.ctx, mute); err != nil {
			t.Fatal(err)
		}
		f.scan()
		f.want(task, 0)
		if err := f.repo.DeleteMute(f.ctx, seedTenantID, seedHumanID, mute.ID); err != nil {
			t.Fatal(err)
		}
		f.scan()
		f.want(task, 1)
	})
}

func TestDueReminderStaysInTheCardsTenant(t *testing.T) {
	f := newReminderFixture(t)
	other, outsider := id.NewID(), id.NewID()
	mustExec(f.ctx, t, f.store, `INSERT INTO tenants (id, name, slug) VALUES ($1, 'reminders', $2)`, other, "reminders-"+other)
	t.Cleanup(func() {
		clean := context.Background()
		_, _ = f.store.Exec(clean, `DELETE FROM notifications WHERE tenant_id=$1`, other)
		if _, err := f.store.Exec(clean, `DELETE FROM tenants WHERE id=$1`, other); err != nil {
			t.Errorf("clean up tenant: %v", err)
		}
	})
	mustExec(f.ctx, t, f.store, `INSERT INTO identities (id, tenant_id, type, display_name) VALUES ($1,$2,'human','Outsider')`, outsider, other)

	// An assignee of another tenant is not told about the card.
	task := f.card()
	f.set(task, `assignee_ids = jsonb_build_array('`+seedHumanID+`','`+outsider+`')`)
	f.scan()
	f.want(task, 1)
	if n := scalar[int](f.ctx, t, f.store, `SELECT count(*)::int FROM notifications
		WHERE resource_id=$1 AND tenant_id=$2 AND recipient_id=$3`, task, seedTenantID, seedHumanID); n != 1 {
		t.Errorf("reminders for the assignee in the card's tenant = %d, want 1", n)
	}

	// The scan covers every tenant and stores the reminder in the card's own.
	workspace, foreign := id.NewID(), id.NewID()
	mustExec(f.ctx, t, f.store, `INSERT INTO workspaces (id, tenant_id, name, slug) VALUES ($1,$2,'w',$3)`, workspace, other, "w-"+workspace)
	mustExec(f.ctx, t, f.store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, due_date, assignee_ids)
		VALUES ($1,$2,$3,1,'task','Foreign','none',1,'open','x',now()+interval '1 hour',jsonb_build_array($4::text))`, foreign, other, workspace, outsider)
	f.scan()
	if n := scalar[int](f.ctx, t, f.store, `SELECT count(*)::int FROM notifications
		WHERE resource_id=$1 AND tenant_id=$2 AND recipient_id=$3`, foreign, other, outsider); n != 1 {
		t.Errorf("reminders in the other tenant = %d, want 1", n)
	}
}

func TestDueReminderIDsAreValid(t *testing.T) {
	f := newReminderFixture(t)
	task := f.card()
	f.scan()
	if got := scalar[string](f.ctx, t, f.store, `SELECT id::text FROM notifications WHERE resource_id=$1`, task); !id.IsValid(got) {
		t.Errorf("reminder id %q is not a UUIDv4", got)
	}
}
