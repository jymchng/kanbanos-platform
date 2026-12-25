package integration

import (
	"context"
	"sync"
	"testing"
	"time"

	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	"github.com/kanbanos/platform/internal/shared/id"
)

// seedAtlasID is a seeded agent. It and Carol have no notification rules; the
// seeded human's rule does not list overdue notifications.
const seedAtlasID = "a2000000-0000-4000-8000-000000000001"

// overdueCard creates a card of Carol's that became due an hour ago.
func (f *reminderFixture) overdueCard() string {
	f.t.Helper()
	task := f.card()
	f.set(task, `due_date = now() - interval '1 hour', assignee_ids = jsonb_build_array('`+seedCarolID+`')`)
	return task
}

func (f *reminderFixture) wantOverdue(taskID string, notices int) {
	f.t.Helper()
	if got := scalar[int](f.ctx, f.t, f.store, `SELECT count(*)::int FROM notifications
		WHERE resource_type='task' AND resource_id=$1 AND type='task.due_date_exceeded'`, taskID); got != notices {
		f.t.Errorf("overdue notifications = %d, want %d", got, notices)
	}
}

func TestOverdueCardIsAnnouncedOncePerAssigneeAndDueDate(t *testing.T) {
	f := newReminderFixture(t)
	task := f.overdueCard()
	f.scan()
	f.wantOverdue(task, 1)

	f.set(task, `assignee_ids = jsonb_build_array('`+seedCarolID+`','`+seedAtlasID+`')`)
	f.scan()
	f.wantOverdue(task, 2)

	f.set(task, `due_date = due_date + interval '30 minutes'`)
	f.scan()
	f.wantOverdue(task, 4)
	f.want(task, 0)
}

func TestCardIsAnnouncedAsDueSoonAndThenAsOverdue(t *testing.T) {
	f := newReminderFixture(t)
	task := f.card()
	f.set(task, `assignee_ids = jsonb_build_array('`+seedCarolID+`')`)
	f.scan()
	f.wantOverdue(task, 0)
	if err := f.svc.SendDueReminders(f.ctx, time.Now().Add(3*time.Hour), f.store.InTx); err != nil {
		t.Fatal(err)
	}
	f.want(task, 1)
	f.wantOverdue(task, 1)
}

func TestOverdueCardIsAnnouncedOnceByConcurrentScans(t *testing.T) {
	f := newReminderFixture(t)
	task := f.overdueCard()
	var scans sync.WaitGroup
	for range 8 {
		scans.Go(func() {
			if err := f.svc.SendDueReminders(f.ctx, time.Now(), f.store.InTx); err != nil {
				t.Errorf("scan: %v", err)
			}
		})
	}
	scans.Wait()
	f.wantOverdue(task, 1)
}

func TestOverdueLookBackAndClosedCards(t *testing.T) {
	for name, tc := range map[string]struct {
		change string
		want   int
	}{
		"23 hours overdue": {`due_date = now() - interval '23 hours'`, 1},
		"25 hours overdue": {`due_date = now() - interval '25 hours'`, 0},
		"completed":        {`state_key = 'completed'`, 0},
		"cancelled":        {`cancelled_at = now()`, 0},
		"archived":         {`archived_at = now()`, 0},
		"unassigned":       {`assignee_ids = '[]'`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReminderFixture(t)
			task := f.overdueCard()
			f.set(task, tc.change)
			f.scan()
			f.wantOverdue(task, tc.want)
		})
	}
}

func TestOverdueNotificationRespectsPreferencesAndMutes(t *testing.T) {
	t.Run("rule for other events only", func(t *testing.T) {
		f := newReminderFixture(t)
		task := f.overdueCard()
		f.set(task, `assignee_ids = jsonb_build_array('`+seedHumanID+`')`)
		f.scan()
		f.wantOverdue(task, 0)
	})
	t.Run("in-app off", func(t *testing.T) {
		f := newReminderFixture(t)
		task := f.overdueCard()
		if err := f.repo.UpsertPreference(f.ctx, seedTenantID, seedCarolID, &dnotification.Preference{
			EventType: dnotification.EventDueExceeded, Channel: dnotification.ChannelInApp, UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = f.store.Exec(context.Background(), `DELETE FROM notification_preferences WHERE event_type=$1`, dnotification.EventDueExceeded)
		})
		f.scan()
		f.wantOverdue(task, 0)
	})
	t.Run("muted card, then unmuted", func(t *testing.T) {
		f := newReminderFixture(t)
		task := f.overdueCard()
		mute := &dnotification.Mute{ID: id.NewID(), TenantID: seedTenantID, OwnerID: seedCarolID,
			ResourceType: "task", ResourceID: task, CreatedAt: time.Now()}
		if err := f.repo.UpsertMute(f.ctx, mute); err != nil {
			t.Fatal(err)
		}
		f.scan()
		f.wantOverdue(task, 0)
		if err := f.repo.DeleteMute(f.ctx, seedTenantID, seedCarolID, mute.ID); err != nil {
			t.Fatal(err)
		}
		f.scan()
		f.wantOverdue(task, 1)
	})
}
