package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/clock"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// switchedAction fails until the rule is repaired.
type switchedAction struct{ works bool }

func (a *switchedAction) Execute(context.Context, *dautomation.Definition, dautomation.Action, devent.Event) error {
	if a.works {
		return nil
	}
	return errors.New("the action does not work")
}

type refusingMailServer struct{}

func (refusingMailServer) Send(context.Context, appnotification.EmailMessage) error {
	return errors.New("mailbox a@example.com unavailable")
}

// alertRule is a rule whose action fails, with the services of a worker.
type alertRule struct {
	t       *testing.T
	ctx     context.Context
	store   *postgres.Store
	id      string
	evt     devent.Event
	action  *switchedAction
	rules   *appautomation.Service
	sending *appnotification.Service
}

func newAlertRule(t *testing.T, policy string, opts ...appnotification.Option) *alertRule {
	t.Helper()
	ctx, store := requireDatabase(t)
	title := id.NewID()
	rule := &alertRule{
		t: t, ctx: ctx, store: store, action: &switchedAction{},
		id: assignmentRule(ctx, t, store, title, `{"type":"create_comment","config":{"body":"x"}}`),
	}
	payload, _ := json.Marshal(map[string]any{"title": title})
	rule.evt = devent.New(seedTenantID, devent.TypeTaskAssigned, "task", id.NewID(), "human", seedHumanID, payload)
	rule.setPolicy(policy)
	cleanDigests(t, store, rule.id)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM email_deliveries WHERE text_body LIKE '%'||$1||'%'`, rule.id)
	})
	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	rule.sending = appnotification.NewService(postgres.NewNotificationRepo(store), policies, opts...)
	rule.rules = appautomation.NewService(postgres.NewAutomationRepo(store), policies, rule.action).WithAlerts(rule.sending)
	return rule
}

func (r *alertRule) setPolicy(policy string) {
	r.t.Helper()
	mustExec(r.ctx, r.t, r.store, `UPDATE automation_definitions SET execution_policy=$2::jsonb WHERE id=$1`, r.id, policy)
}

func (r *alertRule) run() {
	r.t.Helper()
	if err := r.rules.HandleEvent(r.ctx, r.evt); err != nil {
		r.t.Fatal(err)
	}
}

// tick does what the worker does for alerts on each round.
func (r *alertRule) tick() {
	r.t.Helper()
	if _, err := r.rules.FlushDigests(r.ctx, clock.Now()); err != nil {
		r.t.Error(err)
	}
	for {
		n, err := r.sending.DeliverDueAlerts(r.ctx, 20)
		if err != nil {
			r.t.Error(err)
		}
		if n == 0 || err != nil {
			return
		}
	}
}

// inbox lists the alerts that the recipient got, oldest first.
func (r *alertRule) inbox(recipient string) string {
	r.t.Helper()
	return scalar[string](r.ctx, r.t, r.store, `SELECT COALESCE(string_agg(replace(type, 'automation_', ''), ' ' ORDER BY created_at, type), '')
		FROM notifications WHERE resource_id=$1 AND recipient_id=$2`, r.id, recipient)
}

// undelivered returns what the run history says about alerts that failed.
func (r *alertRule) undelivered() string {
	r.t.Helper()
	page, err := r.rules.ListRuns(r.ctx, seedTenantID, r.id, dautomation.RunFilter{}, pagination.PageRequest{Limit: 10})
	if err != nil {
		r.t.Fatal(err)
	}
	var lines []string
	for _, run := range page.Items {
		raw, _ := json.Marshal(run)
		var shown struct {
			Alerts []struct{ Kind, Channel, Recipient, Reason string } `json:"undelivered_alerts"`
		}
		_ = json.Unmarshal(raw, &shown)
		for _, a := range shown.Alerts {
			lines = append(lines, fmt.Sprintf("%s by %s to %s: %s", a.Kind, a.Channel, a.Recipient, a.Reason))
		}
	}
	return strings.Join(lines, "\n")
}

// refuseNotifications makes the database refuse notifications to a recipient
// until the returned function is called.
func refuseNotifications(ctx context.Context, t *testing.T, store *postgres.Store, recipient string) (accept func()) {
	t.Helper()
	mustExec(ctx, t, store, `ALTER TABLE notifications ADD CONSTRAINT refused_recipient CHECK (recipient_id <> '`+recipient+`') NOT VALID`)
	accept = func() {
		_, _ = store.Exec(context.Background(), `ALTER TABLE notifications DROP CONSTRAINT IF EXISTS refused_recipient`)
	}
	t.Cleanup(accept)
	return accept
}

// setClock moves the services to a time and returns how to move them on.
func setClock(t *testing.T, now time.Time) (set func(time.Time)) {
	t.Helper()
	t.Cleanup(func() { clock.NowFunc = time.Now })
	set = func(now time.Time) { clock.NowFunc = func() time.Time { return now } }
	set(now)
	return set
}

func alertEndpoint(ctx context.Context, t *testing.T, store *postgres.Store) string {
	t.Helper()
	endpoint := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO webhook_endpoints (id, tenant_id, url, secret_hash, secret, events, active)
		VALUES ($1,$2,'http://127.0.0.1:1','','s','["automation.failed"]'::jsonb,true)`, endpoint, seedTenantID)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM webhook_endpoints WHERE id=$1`, endpoint) })
	return endpoint
}

func TestAlertThatCannotBeSentIsSentLater(t *testing.T) {
	const otherID = "a1000000-0000-4000-8000-000000000002" // listed twice
	policy := fmt.Sprintf(`{"alert_channels":["in_app","webhook"],"alert_recipients":[%q,%q,%q]}`, seedAdminID, otherID, otherID)
	rule := newAlertRule(t, policy)
	endpoint := alertEndpoint(rule.ctx, t, rule.store)
	webhooks := func() int {
		return scalar[int](rule.ctx, t, rule.store, `SELECT count(*)::int FROM webhook_deliveries WHERE endpoint_id=$1 AND payload->>'aggregate_id'=$2`, endpoint, rule.id)
	}
	start := time.Now()
	set := setClock(t, start)
	accept := refuseNotifications(rule.ctx, t, rule.store, seedAdminID)

	rule.run()
	rule.tick()
	if admin, other, sent := rule.inbox(seedAdminID), rule.inbox(otherID), webhooks(); admin != "" || other != "failed" || sent != 1 {
		t.Errorf("first try: refused recipient got %q, the other %q, webhooks %d; want the other recipient and the webhook served", admin, other, sent)
	}
	accept()
	rule.tick()
	if got := rule.inbox(seedAdminID); got != "" {
		t.Errorf("got %q without a pause before the second try", got)
	}
	set(start.Add(time.Minute))
	rule.tick()
	rule.tick()
	if admin, other, sent := rule.inbox(seedAdminID), rule.inbox(otherID), webhooks(); admin != "failed" || other != "failed" || sent != 1 {
		t.Errorf("after the second try: %q, %q, webhooks %d; want each alert once", admin, other, sent)
	}
	if got := rule.undelivered(); got != "" {
		t.Errorf("run history: %q, want no undelivered alert", got)
	}
}

func TestAlertIsGivenUpAfterTheLastTry(t *testing.T) {
	rule := newAlertRule(t, fmt.Sprintf(`{"alert_channels":["in_app"],"alert_recipients":[%q]}`, seedAdminID))
	start := time.Now().Truncate(time.Second)
	set := setClock(t, start)
	refuseNotifications(rule.ctx, t, rule.store, seedAdminID)
	refusals := 0
	refused := func() int {
		return scalar[int](rule.ctx, t, rule.store, `SELECT attempts FROM automation_alert_deliveries WHERE automation_id=$1`, rule.id)
	}
	rule.run()
	var tries []time.Duration
	if scalar[bool](rule.ctx, t, rule.store, `SELECT to_regclass('automation_alert_deliveries') IS NULL`) {
		t.Fatal("alerts are not queued")
	}
	for at := time.Duration(0); at < 6*time.Hour; at += 30 * time.Second {
		set(start.Add(at))
		rule.tick()
		if n := refused(); n > refusals {
			refusals = n
			tries = append(tries, at)
		}
	}
	want := []time.Duration{0, 30 * time.Second, 90 * time.Second, 210 * time.Second, 450 * time.Second, 930 * time.Second, 1890 * time.Second, 3810 * time.Second}
	if fmt.Sprint(tries) != fmt.Sprint(want) {
		t.Errorf("tries at %v, want %v", tries, want)
	}
	if got := rule.undelivered(); !strings.HasPrefix(got, "failed by in_app to "+seedAdminID+": ") || !strings.Contains(got, "refused_recipient") {
		t.Errorf("run history: %q, want the channel, recipient and reason", got)
	}
}

// Email and webhooks have queues of their own, which can give up later.
func TestRunHistoryShowsAlertsThatOtherQueuesGaveUp(t *testing.T) {
	rule := newAlertRule(t, fmt.Sprintf(`{"alert_channels":["email","webhook"],"alert_recipients":[%q]}`, seedAdminID),
		appnotification.WithWebhookConfig(appnotification.WebhookConfig{MaxAttempts: 1}),
		appnotification.WithEmailConfig(appnotification.EmailConfig{Host: "mail.invalid", From: "kanban@example.com", MaxAttempts: 1}),
		appnotification.WithEmailSender(refusingMailServer{}),
		appnotification.WithEmailResolver(func(context.Context, string, string) (string, error) { return "a@example.com", nil }))
	endpoint := alertEndpoint(rule.ctx, t, rule.store)
	repo := postgres.NewNotificationRepo(rule.store)
	if err := repo.UpsertPreference(rule.ctx, seedTenantID, seedAdminID, &dnotification.Preference{
		EventType: "automation.failed", Channel: dnotification.ChannelEmail, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = repo.DeletePreference(context.Background(), seedTenantID, seedAdminID, "automation.failed", dnotification.ChannelEmail)
	})
	rule.run()
	rule.tick()
	if got := rule.undelivered(); got != "" {
		t.Errorf("before the last try: %q", got)
	}
	if _, err := rule.sending.DeliverDueEmails(rule.ctx, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := rule.sending.DeliverDueWebhooks(rule.ctx, 100); err != nil {
		t.Fatal(err)
	}
	got := rule.undelivered()
	for _, want := range []string{
		"failed by email to " + seedAdminID + ": mailbox (hidden) unavailable",
		"failed by webhook to " + endpoint + ": ",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("run history: %q, want %q in it", got, want)
		}
	}
}

func TestTwoWorkersSendEachAlertOnce(t *testing.T) {
	const alerts = 30
	rule := newAlertRule(t, fmt.Sprintf(`{"alert_channels":["in_app"],"alert_recipients":[%q],"alert_cooldown":"0s"}`, seedAdminID))
	for range alerts {
		rule.run()
	}
	_, second := requireDatabase(t)
	other := appnotification.NewService(postgres.NewNotificationRepo(second), policytest.AllowAll{})
	var wg sync.WaitGroup
	for _, worker := range []*appnotification.Service{rule.sending, other, rule.sending, other} {
		wg.Go(func() {
			for {
				n, err := worker.DeliverDueAlerts(rule.ctx, 5)
				if err != nil {
					t.Error(err)
				}
				if n == 0 || err != nil {
					return
				}
			}
		})
	}
	wg.Wait()
	if got := len(strings.Fields(rule.inbox(seedAdminID))); got != alerts {
		t.Errorf("notifications = %d, want %d", got, alerts)
	}
}

// A worker that stalls longer than its lease must not send what another worker
// has claimed since, nor overwrite its outcome.
func TestStalledWorkerDoesNotSendAnAlertAgain(t *testing.T) {
	rule := newAlertRule(t, fmt.Sprintf(`{"alert_channels":["in_app"],"alert_recipients":[%q]}`, seedAdminID))
	start := time.Now()
	set := setClock(t, start)
	rule.run()
	repo := postgres.NewNotificationRepo(rule.store)
	claimed, err := repo.ClaimAlertDeliveries(rule.ctx, start.Add(time.Second), 20)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claimed %d, %v; want the alert", len(claimed), err)
	}
	set(start.Add(time.Minute))
	rule.tick()
	if got := rule.inbox(seedAdminID); got != "" {
		t.Errorf("sent %q during the lease of the first worker", got)
	}
	set(start.Add(3 * time.Minute))
	rule.tick()
	if got := rule.inbox(seedAdminID); got != "failed" {
		t.Errorf("after the lease: %q, want the alert", got)
	}
	mine, err := repo.CompleteAlertDelivery(rule.ctx, &claimed[0], appnotification.AlertResult{Status: dnotification.WebhookRetrying, NextAttemptAt: start})
	if mine || err != nil {
		t.Errorf("the first worker still owns the alert: %v, %v", mine, err)
	}
}

// In both nights the clocks in Berlin change while it is quiet there.
func TestQuietHoursHoldAlertsUntilTheyEnd(t *testing.T) {
	const quiet = `"quiet_hours":{"start":"22:00","end":"07:00","timezone":"Europe/Berlin"}`
	at := func(value string) time.Time {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	nights := []struct{ name, start, before, end string }{
		{"shorter night", "2026-03-28T23:30:00Z", "2026-03-29T04:59:00Z", "2026-03-29T05:00:00Z"},
		{"longer night", "2026-10-24T22:30:00Z", "2026-10-25T05:59:00Z", "2026-10-25T06:00:00Z"},
	}
	for _, night := range nights {
		for _, tc := range []struct {
			name, policy, want string
			recovers           bool
		}{
			{"alert", `"alert_cooldown":"24h"`, "failed", false},
			{"alert and recovery", `"alert_cooldown":"24h"`, "failed resolved", true},
			{"escalation", `"alert_after_failures":2,"alert_cooldown":"24h","alert_escalation_after":2`, "escalated failed", false},
			{"digest", `"alert_digest":"hourly"`, "digest", false},
			{"digest and recovery", `"alert_digest":"hourly"`, "digest resolved", true},
		} {
			t.Run(night.name+"/"+tc.name, func(t *testing.T) {
				rule := newAlertRule(t, fmt.Sprintf(`{"alert_channels":["in_app"],"alert_recipients":[%q],%s,%s}`, seedAdminID, tc.policy, quiet))
				start := at(night.start)
				set := setClock(t, start)
				for i := range 3 {
					set(start.Add(time.Duration(i) * time.Hour))
					rule.run()
					rule.tick()
				}
				if tc.recovers {
					rule.action.works = true
					rule.run()
				}
				set(at(night.before))
				rule.tick()
				if got := rule.inbox(seedAdminID); got != "" {
					t.Errorf("during quiet hours: %q", got)
				}
				for i := range 3 { // the third round is in the next digest window
					set(at(night.end).Add(time.Duration(i) * 45 * time.Minute))
					rule.tick()
				}
				got := strings.Fields(rule.inbox(seedAdminID))
				if strings.Join(got, " ") != tc.want {
					t.Errorf("after quiet hours: %q, want %q", got, tc.want)
				}
				if strings.HasPrefix(tc.want, "digest") {
					if n := scalar[int](rule.ctx, t, rule.store, `SELECT count(*)::int FROM notifications WHERE resource_id=$1 AND title LIKE '3 alert(s)%'`, rule.id); n != 1 {
						t.Errorf("digests with all three alerts = %d, want 1", n)
					}
				}
			})
		}
	}
}

// The rule's own time zone counts when it is changed while an alert is held.
func TestQuietHoursFollowAChangedTimeZone(t *testing.T) {
	policy := func(zone string) string {
		return fmt.Sprintf(`{"alert_channels":["in_app"],"alert_recipients":[%q],"quiet_hours":{"start":"22:00","end":"07:00","timezone":%q}}`, seedAdminID, zone)
	}
	rule := newAlertRule(t, policy("Europe/Berlin"))
	start := time.Date(2026, 1, 14, 22, 0, 0, 0, time.UTC) // 23:00 in Berlin, 07:00 in Tokyo
	set := setClock(t, start)
	rule.run()
	rule.tick()
	if got := rule.inbox(seedAdminID); got != "" {
		t.Fatalf("during quiet hours: %q", got)
	}
	rule.setPolicy(policy("Asia/Tokyo"))
	set(start.Add(time.Minute))
	rule.tick()
	rule.tick()
	if got := rule.inbox(seedAdminID); got != "failed" {
		t.Errorf("after the change: %q, want the alert once", got)
	}
}

func TestWorkerSendsQueuedAlerts(t *testing.T) {
	rule := newAlertRule(t, fmt.Sprintf(`{"alert_channels":["in_app"],"alert_recipients":[%q]}`, seedAdminID))
	rule.run()
	runWorker(rule.ctx, t, buildWorker(rule.ctx, t))
	waitFor(t, 20*time.Second, "the worker to send the alert", func() bool { return rule.inbox(seedAdminID) == "failed" })
}

// writingAction writes through the event's transaction, as real actions do.
type writingAction struct {
	store *postgres.Store
	fails bool
}

func (a writingAction) Execute(ctx context.Context, def *dautomation.Definition, _ dautomation.Action, evt devent.Event) error {
	if _, err := a.store.Exec(ctx, `INSERT INTO notifications (id, tenant_id, recipient_id, type, title, resource_id) VALUES ($1,$2,$3,'probe',$4,$5)`,
		id.NewID(), def.TenantID, seedAdminID, evt.ID, def.ID); err != nil {
		return err
	}
	if a.fails {
		return errors.New("the action does not work")
	}
	return nil
}

// An alert that cannot be stored must neither undo what the rule did nor make
// the worker handle the event, and so the actions, again.
func TestAlertThatCannotBeQueuedLeavesTheEventAlone(t *testing.T) {
	for _, tc := range []struct {
		name, table, policy string
		fails               bool
		first, second       string // queued alerts after each event
	}{
		{"failure, queue", "automation_alert_deliveries", ``, true, "", "failed"},
		{"failure, history", "automation_alert_history", ``, true, "", "failed"},
		{"failure, state", "automation_alert_state", ``, true, "", "failed"},
		{"escalation", "automation_alert_deliveries", `,"alert_escalation_after":1`, true, "", "escalated failed"},
		{"digest", "automation_alert_deliveries", `,"alert_digest":"daily"`, true, "", "digest"},
		{"recovery", "automation_alert_deliveries", ``, false, "", "resolved"},
		{"recovery, state", "automation_alert_state", ``, false, "", "resolved"},
		{"recovery with a held digest", "automation_alert_deliveries", `,"alert_digest":"daily"`, false, "", "digest resolved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := newAlertRule(t, fmt.Sprintf(`{"alert_channels":["in_app"],"alert_recipients":[%q]%s}`, seedAdminID, tc.policy))
			ctx, store := rule.ctx, rule.store
			mustExec(ctx, t, store, `UPDATE domain_events SET published_at=now() WHERE published_at IS NULL`)
			if !tc.fails { // an earlier failure is open, with an alert that waits for a digest
				mustExec(ctx, t, store, `INSERT INTO automation_alert_state (id, tenant_id, automation_id, status, consecutive_failures, pending_alerts, opened_at, updated_at)
					VALUES ($1,$2,$3,'open',1,1,now(),now())`, id.NewID(), seedTenantID, rule.id)
			}
			state := func() string {
				return scalar[string](ctx, t, store, `SELECT COALESCE((SELECT concat_ws(' ', status, pending_alerts, last_notified_at, last_digest_at, escalated_at)
					FROM automation_alert_state WHERE automation_id=$1), 'none')`, rule.id)
			}
			before := state()
			policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
			rules := appautomation.NewService(postgres.NewAutomationRepo(store), policies, writingAction{store, tc.fails}).WithAlerts(rule.sending)
			handle := func() (evt devent.Event) {
				t.Helper()
				evt = rule.evt
				evt.ID, evt.AggregateID = id.NewID(), id.NewID()
				if err := postgres.NewOutboxPublisher(store).Publish(ctx, evt); err != nil {
					t.Fatal(err)
				}
				got, err := store.ConsumeNext(ctx, nil, func(ctx context.Context, evt devent.Event) error {
					if err := rules.HandleEvent(ctx, evt); err != nil {
						t.Error(err)
					}
					return nil
				})
				if err != nil || got == nil || got.ID != evt.ID {
					t.Fatalf("ConsumeNext = %v, %v", got, err)
				}
				if again, err := store.ConsumeNext(ctx, nil, func(context.Context, devent.Event) error { t.Error("the event was handled twice"); return nil }); again != nil || err != nil {
					t.Errorf("second ConsumeNext = %v, %v; want nothing to do", again, err)
				}
				return evt
			}
			queued := func() string {
				return scalar[string](ctx, t, store, `SELECT COALESCE(string_agg(alert->>'kind', ' ' ORDER BY alert->>'kind'), '') FROM automation_alert_deliveries WHERE automation_id=$1`, rule.id)
			}

			mustExec(ctx, t, store, `ALTER TABLE `+tc.table+` ADD CONSTRAINT refused_alert CHECK (automation_id <> '`+rule.id+`') NOT VALID`)
			accept := func() {
				_, _ = store.Exec(context.Background(), `ALTER TABLE `+tc.table+` DROP CONSTRAINT IF EXISTS refused_alert`)
			}
			t.Cleanup(accept)
			evt := handle()
			accept()

			if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM notifications WHERE resource_id=$1 AND title=$2`, rule.id, evt.ID); n != 1 {
				t.Errorf("writes of the action = %d, want 1", n)
			}
			want := "completed"
			if tc.fails {
				want = "failed"
			}
			if got := scalar[string](ctx, t, store, `SELECT COALESCE(string_agg(status, ' '), '') FROM automation_runs WHERE automation_id=$1`, rule.id); got != want {
				t.Errorf("runs = %q, want one that %s", got, want)
			}
			if got := queued(); got != tc.first {
				t.Errorf("queued alerts = %q, want %q", got, tc.first)
			}
			// Nothing was claimed: a cooldown or an escalation is not used up.
			// The failure itself is counted.
			if after := state(); !tc.fails && after != before || strings.Contains(after, "20") {
				t.Errorf("alert state = %q, before %q; want no claim", after, before)
			}

			handle()
			if got := queued(); got != tc.second {
				t.Errorf("queued alerts after the next event = %q, want %q", got, tc.second)
			}
		})
	}
}
