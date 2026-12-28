package notification_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	appnotification "github.com/kanbanos/platform/internal/application/notification"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// fakeRepo records every call so the service's recipient scoping and filter
// plumbing can be asserted without a database.
type fakeRepo struct {
	created      []dnotification.Notification
	lastFilter   dnotification.InboxFilter
	lastListRecv string
	lastReadRecv string
	markedRead   []string
	markAll      int64
	counts       dnotification.InboxCounts
	rules        []dnotification.Rule
	deletedRules []string

	// Webhook channel state.
	webhooks   []dnotification.WebhookEndpoint
	deliveries []dnotification.WebhookDelivery
	claimed    []dnotification.WebhookDelivery
	completed  []fakeCompletion

	// Inbox follow-up state (preferences, mutes, groups, live stream).
	preferences map[string][]dnotification.Preference
	mutes       []dnotification.Mute
	groups      []dnotification.InboxGroup
	sinceItems  []dnotification.Notification
	groupMarked int64
	lastGroup   string
	lastMute    *dnotification.Mute
	deletedMute []string

	// Email channel state.
	emails          []dnotification.EmailDelivery
	claimedEmails   []dnotification.EmailDelivery
	completedEmails []fakeEmailCompletion
	hidden          map[string]bool // cards outside every scope
}

// fakeCompletion records one delivery outcome written back by the service.
type fakeCompletion struct {
	ID     string
	Result appnotification.WebhookAttemptResult
}

func (*fakeRepo) InTx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (r *fakeRepo) CreateNotification(_ context.Context, n *dnotification.Notification) error {
	r.created = append(r.created, *n)
	return nil
}

func (r *fakeRepo) ListNotifications(_ context.Context, _, recipientID string, filter dnotification.InboxFilter, _ dpolicy.ReadScope, _ pagination.PageRequest) ([]dnotification.Notification, int64, error) {
	r.lastFilter = filter
	r.lastListRecv = recipientID
	return []dnotification.Notification{{ID: "n1", RecipientID: recipientID}}, 1, nil
}

func (r *fakeRepo) MarkRead(_ context.Context, _, recipientID, notificationID string, _ dpolicy.ReadScope, _ time.Time) error {
	r.lastReadRecv = recipientID
	r.markedRead = append(r.markedRead, notificationID)
	return nil
}

func (r *fakeRepo) MarkAllRead(_ context.Context, _, _ string, _ dpolicy.ReadScope, _ time.Time) (int64, error) {
	return r.markAll, nil
}

func (r *fakeRepo) CountInbox(_ context.Context, _, _ string, _ dpolicy.ReadScope) (dnotification.InboxCounts, error) {
	return r.counts, nil
}

// ReadableResource knows the cards that the test hides.
func (r *fakeRepo) ReadableResource(_ context.Context, _ string, _ dpolicy.ReadScope, _, resourceID string) (bool, error) {
	return !r.hidden[resourceID], nil
}

func (r *fakeRepo) UpsertRule(context.Context, *dnotification.Rule) error { return nil }
func (r *fakeRepo) DeleteRule(_ context.Context, _, ruleID string) error {
	r.deletedRules = append(r.deletedRules, ruleID)
	return nil
}
func (r *fakeRepo) ListRules(_ context.Context, _, ownerID string) ([]dnotification.Rule, error) {
	var out []dnotification.Rule
	for _, rule := range r.rules {
		if rule.OwnerID == ownerID {
			out = append(out, rule)
		}
	}
	return out, nil
}

// WebhookRepository fake state, shared by webhook_test.go.

func (r *fakeRepo) CreateWebhook(_ context.Context, w *dnotification.WebhookEndpoint) error {
	r.webhooks = append(r.webhooks, *w)
	return nil
}

func (r *fakeRepo) GetWebhook(_ context.Context, _, webhookID string) (*dnotification.WebhookEndpoint, error) {
	for _, w := range r.webhooks {
		if w.ID == webhookID {
			cp := w
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("webhook not found")
}

func (r *fakeRepo) UpdateWebhook(_ context.Context, w *dnotification.WebhookEndpoint) error {
	for i := range r.webhooks {
		if r.webhooks[i].ID == w.ID {
			r.webhooks[i] = *w
			return nil
		}
	}
	return apperrors.NotFound("webhook not found")
}

func (r *fakeRepo) DeleteWebhook(_ context.Context, _, webhookID string) error {
	for i := range r.webhooks {
		if r.webhooks[i].ID == webhookID {
			r.webhooks = append(r.webhooks[:i], r.webhooks[i+1:]...)
			return nil
		}
	}
	return apperrors.NotFound("webhook not found")
}

func (r *fakeRepo) ListDueReminders(context.Context, string, time.Time, time.Time) ([]dnotification.DueReminder, error) {
	return nil, nil
}

func (r *fakeRepo) ListWebhooks(_ context.Context, _ string) ([]dnotification.WebhookEndpoint, error) {
	return r.webhooks, nil
}

func (r *fakeRepo) CreateWebhookDeliveries(_ context.Context, deliveries []dnotification.WebhookDelivery) error {
	r.deliveries = append(r.deliveries, deliveries...)
	return nil
}

func (r *fakeRepo) ClaimWebhookDeliveries(_ context.Context, _ time.Time, limit int) ([]dnotification.WebhookDelivery, error) {
	if len(r.claimed) > limit {
		return r.claimed[:limit], nil
	}
	return r.claimed, nil
}

func (r *fakeRepo) CompleteWebhookDelivery(_ context.Context, id string, result appnotification.WebhookAttemptResult) error {
	r.completed = append(r.completed, fakeCompletion{ID: id, Result: result})
	return nil
}

func (r *fakeRepo) GetWebhookDelivery(_ context.Context, _, deliveryID string) (*dnotification.WebhookDelivery, error) {
	for _, d := range r.deliveries {
		if d.ID == deliveryID {
			cp := d
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("delivery not found")
}

func (r *fakeRepo) ListWebhookDeliveries(_ context.Context, _, endpointID string, page pagination.PageRequest) ([]dnotification.WebhookDelivery, int64, error) {
	var out []dnotification.WebhookDelivery
	for _, d := range r.deliveries {
		if endpointID == "" || d.EndpointID == endpointID {
			out = append(out, d)
		}
	}
	return out, int64(len(out)), nil
}

// fakeEmailCompletion records one email delivery outcome written back by the
// service.
type fakeEmailCompletion struct {
	ID     string
	Result appnotification.EmailAttemptResult
}

func (*fakeRepo) CreateAlertDeliveries(context.Context, []dautomation.AlertDelivery) error {
	return nil
}

func (*fakeRepo) ClaimAlertDeliveries(context.Context, time.Time, int) ([]dautomation.AlertDelivery, error) {
	return nil, nil
}

func (*fakeRepo) CompleteAlertDelivery(context.Context, *dautomation.AlertDelivery, appnotification.AlertResult) (bool, error) {
	return true, nil
}

func (r *fakeRepo) CreateEmailDeliveries(_ context.Context, deliveries []dnotification.EmailDelivery) error {
	r.emails = append(r.emails, deliveries...)
	return nil
}

func (r *fakeRepo) ClaimEmailDeliveries(_ context.Context, _ time.Time, limit int) ([]dnotification.EmailDelivery, error) {
	if len(r.claimedEmails) > limit {
		return r.claimedEmails[:limit], nil
	}
	return r.claimedEmails, nil
}

func (r *fakeRepo) CompleteEmailDelivery(_ context.Context, id string, result appnotification.EmailAttemptResult) error {
	r.completedEmails = append(r.completedEmails, fakeEmailCompletion{ID: id, Result: result})
	return nil
}

func (r *fakeRepo) GetEmailDelivery(_ context.Context, _, deliveryID string, _ dpolicy.ReadScope) (*dnotification.EmailDelivery, error) {
	for _, d := range r.emails {
		if d.ID == deliveryID {
			cp := d
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("email delivery")
}

func (r *fakeRepo) ListEmailDeliveries(_ context.Context, _, recipientID string, _ dpolicy.ReadScope, _ pagination.PageRequest) ([]dnotification.EmailDelivery, int64, error) {
	var out []dnotification.EmailDelivery
	for _, d := range r.emails {
		if d.RecipientID == recipientID {
			out = append(out, d)
		}
	}
	return out, int64(len(out)), nil
}

func (r *fakeRepo) ListSince(_ context.Context, _, _ string, since time.Time, _ dpolicy.ReadScope, _ int) ([]dnotification.Notification, error) {
	var out []dnotification.Notification
	for _, n := range r.sinceItems {
		if !n.CreatedAt.Before(since) {
			out = append(out, n)
		}
	}
	return out, nil
}

func (r *fakeRepo) MarkGroupRead(_ context.Context, _, recipientID, resourceType, resourceID string, _ dpolicy.ReadScope, _ time.Time) (int64, error) {
	r.lastListRecv = recipientID
	r.lastGroup = resourceType + "/" + resourceID
	return r.groupMarked, nil
}

func (r *fakeRepo) ListGroups(_ context.Context, _, recipientID string, _ dpolicy.ReadScope) ([]dnotification.InboxGroup, error) {
	r.lastListRecv = recipientID
	return r.groups, nil
}

func (r *fakeRepo) ListPreferences(_ context.Context, _, ownerID string) ([]dnotification.Preference, error) {
	return r.preferences[ownerID], nil
}

func (r *fakeRepo) UpsertPreference(_ context.Context, _, ownerID string, p *dnotification.Preference) error {
	if r.preferences == nil {
		r.preferences = map[string][]dnotification.Preference{}
	}
	r.preferences[ownerID] = append(r.preferences[ownerID], *p)
	return nil
}

func (r *fakeRepo) DeletePreference(_ context.Context, _, ownerID, eventType string, channel dnotification.Channel) error {
	rows := r.preferences[ownerID]
	var kept []dnotification.Preference
	for _, p := range rows {
		if p.EventType != eventType || p.Channel != channel {
			kept = append(kept, p)
		}
	}
	r.preferences[ownerID] = kept
	return nil
}

func (r *fakeRepo) ListMutes(_ context.Context, _, ownerID string) ([]dnotification.Mute, error) {
	var out []dnotification.Mute
	for _, m := range r.mutes {
		if m.OwnerID == ownerID {
			out = append(out, m)
		}
	}
	return out, nil
}

func (r *fakeRepo) UpsertMute(_ context.Context, m *dnotification.Mute) error {
	r.lastMute = m
	var kept []dnotification.Mute
	for _, existing := range r.mutes {
		if existing.OwnerID != m.OwnerID || existing.ResourceType != m.ResourceType || existing.ResourceID != m.ResourceID {
			kept = append(kept, existing)
		}
	}
	r.mutes = append(kept, *m)
	return nil
}

func (r *fakeRepo) DeleteMute(_ context.Context, _, ownerID, muteID string) error {
	r.deletedMute = append(r.deletedMute, muteID)
	var kept []dnotification.Mute
	for _, m := range r.mutes {
		if m.OwnerID != ownerID || m.ID != muteID {
			kept = append(kept, m)
		}
	}
	r.mutes = kept
	return nil
}

func (r *fakeRepo) ActiveMute(_ context.Context, _, ownerID, resourceType, resourceID string, at time.Time) (bool, error) {
	for _, m := range r.mutes {
		if m.OwnerID == ownerID && m.ResourceType == resourceType && m.ResourceID == resourceID && m.Active(at) {
			return true, nil
		}
	}
	return false, nil
}

func agentCtx(id string) context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: id, TenantID: "t1", Type: appctx.ActorAgent,
	})
}

func TestDispatchEventCancelNotifiesReporterAndAssignees(t *testing.T) {
	repo := &fakeRepo{}
	svc := appnotification.NewService(repo, testPolicy())
	err := svc.DispatchEvent(context.Background(), map[string]any{
		"recipient_ids": []any{"u1", "u2"},
		"reporter_id":   "u1",
		"assignee_ids":  []any{"u2", "u1"},
	}, "t1", "task.cancelled", "task", "task-1")
	if err != nil {
		t.Fatalf("DispatchEvent: %v", err)
	}
	if len(repo.created) != 2 {
		t.Fatalf("created %d notifications, want 2: %+v", len(repo.created), repo.created)
	}
	for _, n := range repo.created {
		if n.Type != dnotification.EventCancelled {
			t.Errorf("type = %q, want %q", n.Type, dnotification.EventCancelled)
		}
	}
}

func TestDispatchEventCancelFallsBackToPayloadAudience(t *testing.T) {
	repo := &fakeRepo{}
	svc := appnotification.NewService(repo, testPolicy())
	err := svc.DispatchEvent(context.Background(), map[string]any{
		"reporter_id":  "u-reporter",
		"assignee_ids": []any{"u-a1", "u-reporter"},
	}, "t1", "task.cancelled", "task", "task-1")
	if err != nil {
		t.Fatalf("DispatchEvent: %v", err)
	}
	if len(repo.created) != 2 || repo.created[0].RecipientID != "u-reporter" || repo.created[1].RecipientID != "u-a1" {
		t.Fatalf("unexpected recipients: %+v", repo.created)
	}
}

func TestDispatchEventReopenNotifiesAudience(t *testing.T) {
	repo := &fakeRepo{}
	svc := appnotification.NewService(repo, testPolicy())
	if err := svc.DispatchEvent(context.Background(), map[string]any{
		"recipient_ids": []any{"u1"},
	}, "t1", "task.reopened", "task", "task-1"); err != nil {
		t.Fatalf("DispatchEvent: %v", err)
	}
	if len(repo.created) != 1 || repo.created[0].Type != dnotification.EventReopened {
		t.Fatalf("unexpected notifications: %+v", repo.created)
	}
}

func TestDispatchEventMentionNotification(t *testing.T) {
	repo := &fakeRepo{}
	svc := appnotification.NewService(repo, testPolicy())
	err := svc.DispatchEvent(context.Background(), map[string]any{
		"mentions": []any{"u1", "u2", "u1"},
		"body":     "please look @u1",
	}, "t1", "comment.created", "task", "task-1")
	if err != nil {
		t.Fatalf("DispatchEvent: %v", err)
	}
	if len(repo.created) != 2 {
		t.Fatalf("created %d notifications, want 2 (duplicates deduped): %+v", len(repo.created), repo.created)
	}
	if repo.created[0].RecipientID != "u1" || repo.created[1].RecipientID != "u2" {
		t.Fatalf("unexpected recipients: %+v", repo.created)
	}
	for _, n := range repo.created {
		if n.Type != dnotification.EventMentioned {
			t.Errorf("type = %q, want %q", n.Type, dnotification.EventMentioned)
		}
		if n.Channel != dnotification.ChannelInApp {
			t.Errorf("channel = %q, want in_app", n.Channel)
		}
		if n.ResourceType != "task" || n.ResourceID != "task-1" {
			t.Errorf("resource = %s/%s, want task/task-1", n.ResourceType, n.ResourceID)
		}
	}
}

func TestDispatchEventRespectsRecipientRules(t *testing.T) {
	repo := &fakeRepo{rules: []dnotification.Rule{{
		ID: "rule-1", TenantID: "t1", OwnerID: "u1",
		EventTypes: []string{dnotification.EventAssigned}, Enabled: true,
	}}}
	svc := appnotification.NewService(repo, testPolicy())
	if err := svc.DispatchEvent(context.Background(), map[string]any{
		"mentions": []any{"u1", "u2"},
	}, "t1", "comment.created", "task", "task-1"); err != nil {
		t.Fatalf("DispatchEvent: %v", err)
	}
	if len(repo.created) != 1 || repo.created[0].RecipientID != "u2" {
		t.Fatalf("rule filtering failed, created: %+v", repo.created)
	}
}

func TestListRejectsForeignRecipient(t *testing.T) {
	svc := appnotification.NewService(&fakeRepo{}, testPolicy())
	_, err := svc.List(agentCtx("u1"), "t1", "u2", dnotification.InboxFilter{}, pagination.PageRequest{})
	if !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
}

func TestListRejectsTenantMismatch(t *testing.T) {
	svc := appnotification.NewService(&fakeRepo{}, testPolicy())
	_, err := svc.List(agentCtx("u1"), "t2", "u1", dnotification.InboxFilter{}, pagination.PageRequest{})
	if !apperrors.Is(err, apperrors.CodeTenantMismatch) {
		t.Fatalf("expected tenant mismatch, got %v", err)
	}
}

func TestListRejectsUnknownFilter(t *testing.T) {
	svc := appnotification.NewService(&fakeRepo{}, testPolicy())
	_, err := svc.List(agentCtx("u1"), "t1", "u1", dnotification.InboxFilter{Category: "everything"}, pagination.PageRequest{})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation error, got %v", err)
	}
}

func TestListPassesFilterToRepository(t *testing.T) {
	repo := &fakeRepo{}
	svc := appnotification.NewService(repo, testPolicy())
	filter := dnotification.InboxFilter{Category: dnotification.InboxMentioned, UnreadOnly: true}
	page, err := svc.List(agentCtx("u1"), "t1", "u1", filter, pagination.PageRequest{Limit: 10, Offset: 5})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if repo.lastFilter != filter {
		t.Fatalf("filter = %+v, want %+v", repo.lastFilter, filter)
	}
	if repo.lastListRecv != "u1" {
		t.Fatalf("recipient = %q, want u1", repo.lastListRecv)
	}
	if page.Total != 1 || page.Limit != 10 || page.Offset != 5 {
		t.Fatalf("unexpected page metadata: %+v", page)
	}
}

func TestMarkReadIsRecipientScoped(t *testing.T) {
	repo := &fakeRepo{}
	svc := appnotification.NewService(repo, testPolicy())
	if err := svc.MarkRead(agentCtx("u1"), "t1", "u1", "n1"); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if repo.lastReadRecv != "u1" || len(repo.markedRead) != 1 || repo.markedRead[0] != "n1" {
		t.Fatalf("unexpected mark-read call: recipient=%q ids=%v", repo.lastReadRecv, repo.markedRead)
	}
	if err := svc.MarkRead(agentCtx("u1"), "t1", "u2", "n1"); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("expected forbidden for another identity's inbox, got %v", err)
	}
}

func TestMarkAllReadAndCounts(t *testing.T) {
	repo := &fakeRepo{
		markAll: 4,
		counts:  dnotification.InboxCounts{Total: 9, Unread: 4, Mentioned: 2, Assigned: 1, ReviewRequested: 1},
	}
	svc := appnotification.NewService(repo, testPolicy())
	n, err := svc.MarkAllRead(agentCtx("u1"), "t1", "u1")
	if err != nil || n != 4 {
		t.Fatalf("MarkAllRead = %d, %v; want 4", n, err)
	}
	counts, err := svc.Counts(agentCtx("u1"), "t1", "u1")
	if err != nil {
		t.Fatalf("Counts: %v", err)
	}
	if counts.Unread != 4 || counts.Mentioned != 2 || counts.ReviewRequested != 1 {
		t.Fatalf("unexpected counts: %+v", counts)
	}
	if _, err := svc.MarkAllRead(agentCtx("u1"), "t1", "u2"); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("expected forbidden for another identity's inbox, got %v", err)
	}
}

func TestDispatchEventRespectsPreferences(t *testing.T) {
	repo := &fakeRepo{preferences: map[string][]dnotification.Preference{
		"u1": {{EventType: dnotification.EventMentioned, Channel: dnotification.ChannelInApp, Enabled: false}},
	}}
	svc := appnotification.NewService(repo, testPolicy())
	if err := svc.DispatchEvent(context.Background(), map[string]any{
		"mentions": []any{"u1", "u2"},
	}, "t1", "comment.created", "task", "task-1"); err != nil {
		t.Fatalf("DispatchEvent: %v", err)
	}
	if len(repo.created) != 1 || repo.created[0].RecipientID != "u2" {
		t.Fatalf("preference filtering failed, created: %+v", repo.created)
	}
}

func TestDispatchEventSuppressesMutedResource(t *testing.T) {
	future := time.Now().Add(time.Hour)
	past := time.Now().Add(-time.Hour)
	repo := &fakeRepo{mutes: []dnotification.Mute{
		{ID: "m1", OwnerID: "u1", ResourceType: "task", ResourceID: "task-1"},
		{ID: "m2", OwnerID: "u2", ResourceType: "task", ResourceID: "task-1", Until: &past},
	}}
	svc := appnotification.NewService(repo, testPolicy())
	if err := svc.DispatchEvent(context.Background(), map[string]any{
		"mentions": []any{"u1", "u2"},
	}, "t1", "comment.created", "task", "task-1"); err != nil {
		t.Fatalf("DispatchEvent: %v", err)
	}
	if len(repo.created) != 1 || repo.created[0].RecipientID != "u2" {
		t.Fatalf("mute filtering failed, created: %+v", repo.created)
	}

	// A snooze that has not expired suppresses too; another resource is unaffected.
	repo.mutes = []dnotification.Mute{{ID: "m3", OwnerID: "u1", ResourceType: "task", ResourceID: "task-1", Until: &future}}
	repo.created = nil
	if err := svc.DispatchEvent(context.Background(), map[string]any{
		"mentions": []any{"u1"},
	}, "t1", "comment.created", "task", "task-1"); err != nil {
		t.Fatalf("DispatchEvent: %v", err)
	}
	if len(repo.created) != 0 {
		t.Fatalf("active snooze did not suppress: %+v", repo.created)
	}
	if err := svc.DispatchEvent(context.Background(), map[string]any{
		"mentions": []any{"u1"},
	}, "t1", "comment.created", "task", "task-2"); err != nil {
		t.Fatalf("DispatchEvent: %v", err)
	}
	if len(repo.created) != 1 {
		t.Fatalf("mute leaked to another resource: %+v", repo.created)
	}
}

func TestPreferencesAreIdentityScoped(t *testing.T) {
	repo := &fakeRepo{}
	svc := appnotification.NewService(repo, testPolicy())

	if _, err := svc.ListPreferences(context.Background(), "t1"); !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Fatalf("expected unauthorized without identity, got %v", err)
	}
	if _, err := svc.ListPreferences(agentCtx("u1"), "t2"); !apperrors.Is(err, apperrors.CodeTenantMismatch) {
		t.Fatalf("expected tenant mismatch, got %v", err)
	}
	if _, err := svc.UpdatePreferences(agentCtx("u1"), "t1", []appnotification.PreferenceInput{{EventType: "", Channel: dnotification.ChannelInApp}}); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation for empty event type, got %v", err)
	}
	if _, err := svc.UpdatePreferences(agentCtx("u1"), "t1", []appnotification.PreferenceInput{{EventType: "task.assigned", Channel: "pigeon"}}); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation for unknown channel, got %v", err)
	}

	prefs, err := svc.UpdatePreferences(agentCtx("u1"), "t1", []appnotification.PreferenceInput{
		{EventType: "task.assigned", Channel: dnotification.ChannelInApp, Enabled: false},
	})
	if err != nil {
		t.Fatalf("UpdatePreferences: %v", err)
	}
	if len(prefs) != 1 || prefs[0].Enabled {
		t.Fatalf("unexpected preferences: %+v", prefs)
	}
	if len(repo.preferences["u1"]) != 1 || len(repo.preferences["u2"]) != 0 {
		t.Fatalf("preference stored under the wrong owner: %+v", repo.preferences)
	}
	if err := svc.DeletePreference(agentCtx("u1"), "t1", "task.assigned", dnotification.ChannelInApp); err != nil {
		t.Fatalf("DeletePreference: %v", err)
	}
	if len(repo.preferences["u1"]) != 0 {
		t.Fatalf("preference not deleted: %+v", repo.preferences)
	}
}

func TestMuteResourceAndUndo(t *testing.T) {
	repo := &fakeRepo{}
	svc := appnotification.NewService(repo, testPolicy())

	if _, err := svc.MuteResource(context.Background(), "t1", appnotification.MuteInput{ResourceType: "task", ResourceID: "task-1"}); !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Fatalf("expected unauthorized without identity, got %v", err)
	}
	if _, err := svc.MuteResource(agentCtx("u1"), "t1", appnotification.MuteInput{ResourceType: "task"}); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation for missing resource, got %v", err)
	}
	past := time.Now().Add(-time.Minute)
	if _, err := svc.MuteResource(agentCtx("u1"), "t1", appnotification.MuteInput{ResourceType: "task", ResourceID: "task-1", Until: &past}); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation for past snooze, got %v", err)
	}

	mute, err := svc.MuteResource(agentCtx("u1"), "t1", appnotification.MuteInput{ResourceType: "task", ResourceID: "task-1"})
	if err != nil {
		t.Fatalf("MuteResource: %v", err)
	}
	if mute.OwnerID != "u1" || mute.ResourceID != "task-1" || mute.Until != nil {
		t.Fatalf("unexpected mute: %+v", mute)
	}
	mutes, err := svc.ListMutes(agentCtx("u1"), "t1")
	if err != nil || len(mutes) != 1 {
		t.Fatalf("ListMutes = %+v, %v", mutes, err)
	}
	if err := svc.Unmute(agentCtx("u1"), "t1", mute.ID); err != nil {
		t.Fatalf("Unmute: %v", err)
	}
	if len(repo.deletedMute) != 1 || repo.deletedMute[0] != mute.ID {
		t.Fatalf("unexpected deleted mutes: %v", repo.deletedMute)
	}
}

func TestGroupsAndGroupMarkReadAreRecipientScoped(t *testing.T) {
	repo := &fakeRepo{
		groups:      []dnotification.InboxGroup{{ResourceType: "task", ResourceID: "task-1", Total: 3, Unread: 2}},
		groupMarked: 2,
	}
	svc := appnotification.NewService(repo, testPolicy())

	groups, err := svc.Groups(agentCtx("u1"), "t1", "u1")
	if err != nil || len(groups) != 1 || groups[0].Unread != 2 {
		t.Fatalf("Groups = %+v, %v", groups, err)
	}
	if repo.lastListRecv != "u1" {
		t.Fatalf("groups queried recipient %q, want u1", repo.lastListRecv)
	}
	marked, err := svc.MarkGroupRead(agentCtx("u1"), "t1", "u1", "task", "task-1")
	if err != nil || marked != 2 {
		t.Fatalf("MarkGroupRead = %d, %v; want 2", marked, err)
	}
	if repo.lastGroup != "task/task-1" {
		t.Fatalf("group = %q, want task/task-1", repo.lastGroup)
	}
	if _, err := svc.MarkGroupRead(agentCtx("u1"), "t1", "u2", "task", "task-1"); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("expected forbidden for another identity, got %v", err)
	}
	if _, err := svc.MarkGroupRead(agentCtx("u1"), "t1", "u1", "", "task-1"); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation for missing resource type, got %v", err)
	}
}

func TestSinceIsRecipientScoped(t *testing.T) {
	now := time.Now()
	repo := &fakeRepo{sinceItems: []dnotification.Notification{
		{ID: "n1", RecipientID: "u1", CreatedAt: now},
		{ID: "n2", RecipientID: "u1", CreatedAt: now.Add(-time.Hour)},
	}}
	svc := appnotification.NewService(repo, testPolicy())
	items, err := svc.Since(agentCtx("u1"), "t1", "u1", now.Add(-time.Minute), 0)
	if err != nil {
		t.Fatalf("Since: %v", err)
	}
	if len(items) != 1 || items[0].ID != "n1" {
		t.Fatalf("Since = %+v, want only n1", items)
	}
	if _, err := svc.Since(agentCtx("u1"), "t1", "u2", now, 10); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("expected forbidden for another identity, got %v", err)
	}
}

// cards is a CardSource and a TaskWatcherSource.
type cards struct {
	byID     map[string]*dtask.Task
	watchers []string
}

func (c cards) Get(_ context.Context, _, taskID string) (*dtask.Task, error) {
	if card, ok := c.byID[taskID]; ok {
		return card, nil
	}
	return nil, apperrors.NotFound("task not found")
}

func (c cards) ListWatcherIDs(context.Context, string, string) ([]string, error) {
	return c.watchers, nil
}

func TestNotificationsNameTheirCard(t *testing.T) {
	source := cards{watchers: []string{"u1", "watcher"}, byID: map[string]*dtask.Task{
		"card": {Number: 12, Title: "Fix login"},
		"long": {Number: 13, Title: strings.Repeat("ü", 200)},
	}}
	ids := []any{"u1"}
	for name, tc := range map[string]struct {
		event, card string
		payload     map[string]any
		titles      []string
		body        string
	}{
		"assigned": {"task.assigned", "card", map[string]any{"assignee_ids": ids},
			[]string{"#12 Fix login was assigned to you", "#12 Fix login has new assignees"}, ""},
		"cancelled": {"task.cancelled", "card", map[string]any{"recipient_ids": ids, "reason": "Not needed"},
			[]string{"#12 Fix login was cancelled", "#12 Fix login was cancelled"}, "Not needed"},
		"reopened": {"task.reopened", "card", map[string]any{"recipient_ids": ids, "note": "Needed again"},
			[]string{"#12 Fix login was reopened", "#12 Fix login was reopened"}, "Needed again"},
		"mentioned": {"comment.created", "card", map[string]any{"mentions": ids, "body": "Look"},
			[]string{"You were mentioned on #12 Fix login"}, "Look"},
		"approval": {"approval.requested", "card", map[string]any{"approvers": ids},
			[]string{"#12 Fix login needs your approval", "#12 Fix login needs your approval"}, ""},
		"automation": {"task.assigned", "card", map[string]any{"assignee_ids": ids, "automation": "stale", "title": "Stale cards"},
			[]string{"#12 Fix login: Stale cards", "#12 Fix login: Stale cards"}, "Stale cards"},
		"deleted card": {"task.assigned", "gone", map[string]any{"assignee_ids": ids},
			[]string{"Task assigned to you", "Task assigned to you"}, ""},
		"long title": {"comment.created", "long", map[string]any{"mentions": ids},
			[]string{"You were mentioned on #13 " + strings.Repeat("ü", 60) + "…"}, ""},
	} {
		repo := &fakeRepo{}
		svc := appnotification.NewService(repo, testPolicy(), appnotification.WithCards(source), appnotification.WithTaskWatchers(source))
		if err := svc.DispatchEvent(context.Background(), tc.payload, "t1", tc.event, "task", tc.card); err != nil {
			t.Fatal(name, err)
		}
		var titles []string
		for _, n := range repo.created {
			titles = append(titles, n.Title)
			if n.Body != tc.body {
				t.Errorf("%s: body = %q, want %q", name, n.Body, tc.body)
			}
		}
		if !slices.Equal(titles, tc.titles) {
			t.Errorf("%s: titles = %q, want %q", name, titles, tc.titles)
		}
	}
}

func TestWorkflowNoticeNamesItsCard(t *testing.T) {
	repo := &fakeRepo{}
	svc := appnotification.NewService(repo, testPolicy(), appnotification.WithCards(cards{byID: map[string]*dtask.Task{"card": {Number: 12, Title: "Fix login"}}}))
	if err := svc.NotifyTask(context.Background(), "t1", []string{"u1"}, "Ready for QA", "", "task", "card"); err != nil {
		t.Fatal(err)
	}
	if got := repo.created[0].Title; got != "#12 Fix login: Ready for QA" {
		t.Errorf("title = %q", got)
	}
}
