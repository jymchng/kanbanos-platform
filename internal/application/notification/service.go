// Package notification implements the notification engine (PRD 23):
// rule-based routing of domain events into in-app notifications.
package notification

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// Repository abstracts notification persistence.
type Repository interface {
	// InTx runs fn in one transaction that the repository joins through ctx.
	InTx(ctx context.Context, fn func(ctx context.Context) error) error

	// CreateNotification does nothing when the id is already stored.
	CreateNotification(ctx context.Context, n *dnotification.Notification) error
	ListNotifications(ctx context.Context, tenantID, recipientID string, filter dnotification.InboxFilter, scope dpolicy.ReadScope, page pagination.PageRequest) ([]dnotification.Notification, int64, error)
	ListSince(ctx context.Context, tenantID, recipientID string, since time.Time, scope dpolicy.ReadScope, limit int) ([]dnotification.Notification, error)
	MarkRead(ctx context.Context, tenantID, recipientID, notificationID string, scope dpolicy.ReadScope, at time.Time) error
	MarkAllRead(ctx context.Context, tenantID, recipientID string, scope dpolicy.ReadScope, at time.Time) (int64, error)
	MarkGroupRead(ctx context.Context, tenantID, recipientID, resourceType, resourceID string, scope dpolicy.ReadScope, at time.Time) (int64, error)
	CountInbox(ctx context.Context, tenantID, recipientID string, scope dpolicy.ReadScope) (dnotification.InboxCounts, error)
	ListGroups(ctx context.Context, tenantID, recipientID string, scope dpolicy.ReadScope) ([]dnotification.InboxGroup, error)
	// ReadableResource reports whether the scope covers what a notification or
	// an email is about.
	ReadableResource(ctx context.Context, tenantID string, scope dpolicy.ReadScope, resourceType, resourceID string) (bool, error)

	UpsertRule(ctx context.Context, r *dnotification.Rule) error
	DeleteRule(ctx context.Context, tenantID, ruleID string) error
	ListRules(ctx context.Context, tenantID, ownerID string) ([]dnotification.Rule, error)

	// ListDueReminders returns the reminders of a kind (EventDueApproaching or
	// EventDueExceeded) not yet in an inbox, for open cards of all tenants
	// that are due in [from, until).
	ListDueReminders(ctx context.Context, kind string, from, until time.Time) ([]dnotification.DueReminder, error)

	WebhookRepository
	EmailRepository
	AlertRepository

	ListPreferences(ctx context.Context, tenantID, ownerID string) ([]dnotification.Preference, error)
	UpsertPreference(ctx context.Context, tenantID, ownerID string, p *dnotification.Preference) error
	DeletePreference(ctx context.Context, tenantID, ownerID, eventType string, channel dnotification.Channel) error

	ListMutes(ctx context.Context, tenantID, ownerID string) ([]dnotification.Mute, error)
	UpsertMute(ctx context.Context, m *dnotification.Mute) error
	DeleteMute(ctx context.Context, tenantID, ownerID, muteID string) error
	ActiveMute(ctx context.Context, tenantID, ownerID, resourceType, resourceID string, at time.Time) (bool, error)
}

// TaskWatcherSource lists the identities watching a card. The task
// repository implements it, so watching subscribes an identity to the same
// task events as assignees and the reporter.
type TaskWatcherSource interface {
	ListWatcherIDs(ctx context.Context, tenantID, taskID string) ([]string, error)
}

// WithTaskWatchers enables fan-out to card watchers.
func WithTaskWatchers(source TaskWatcherSource) Option {
	return func(s *Service) { s.watchers = source }
}

// Service implements notification use cases, including the webhook and email
// delivery channels (see webhook.go and email.go).
type Service struct {
	repo          Repository
	enforcer      apppolicy.Reader
	webhook       WebhookConfig
	httpClient    *http.Client
	email         EmailConfig
	emailSender   EmailSender
	emailResolver EmailResolver
	watchers      TaskWatcherSource
	cards         CardSource
}

// NewService constructs the notification service. The enforcer guards webhook
// management and other identities' rules. Options tune webhook delivery; the
// defaults are production settings.
func NewService(repo Repository, enforcer apppolicy.Reader, opts ...Option) *Service {
	s := &Service{repo: repo, enforcer: enforcer, webhook: DefaultWebhookConfig()}
	for _, opt := range opts {
		opt(s)
	}
	if s.httpClient == nil {
		s.httpClient = newWebhookClient(s.webhook)
	}
	return s
}

// NotifyTask writes an in-app notification for each recipient. It is the
// system path used by workflow post-transition notify actions (no policy
// check: the action already ran under the transition's authorization).
func (s *Service) NotifyTask(ctx context.Context, tenantID string, recipientIDs []string,
	title, body, resourceType, resourceID string) error {
	card, err := s.cardName(ctx, tenantID, resourceType, resourceID)
	if err != nil {
		return err
	}
	title = cardTitle("task.action", card, title)
	now := clock.Now()
	for _, recipient := range recipientIDs {
		if recipient == "" {
			continue
		}
		n := &dnotification.Notification{
			ID: appid.NewID(), TenantID: tenantID, RecipientID: recipient,
			Channel: dnotification.ChannelInApp, Type: "task.action",
			Title: title, Body: body, ResourceType: resourceType,
			ResourceID: resourceID, CreatedAt: now,
		}
		if err := s.repo.CreateNotification(ctx, n); err != nil {
			return err
		}
	}
	return nil
}

// DispatchEvent routes one domain event to recipients according to their
// notification rules (PRD 23). Only the well-known recipient-derivable
// events are dispatched; other events are ignored.
func (s *Service) DispatchEvent(ctx context.Context, evt map[string]any, tenantID, eventType, resourceType, resourceID string) error {
	recipients, notifType, general := deriveRecipients(eventType, evt)
	addressed := len(recipients)
	// Watchers join the audience of task notifications (but not mention or
	// comment rows, whose type is specific to the people addressed there).
	if s.watchers != nil && resourceType == "task" && resourceID != "" &&
		notifType != "" && notifType != dnotification.EventMentioned &&
		notifType != dnotification.EventCommentCreated {
		watchers, err := s.watchers.ListWatcherIDs(ctx, tenantID, resourceID)
		if err != nil {
			return err
		}
		recipients = append(recipients, watchers...)
	}
	if len(recipients) == 0 {
		return nil
	}
	card, err := s.cardName(ctx, tenantID, resourceType, resourceID)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(recipients))
	for i, recipient := range recipients {
		if recipient == "" || seen[recipient] {
			continue
		}
		seen[recipient] = true
		title := cardTitle(notifType, card, general)
		if rule, automated := evt["automation"].(string); automated && card != "" {
			// A rule's message uses the assigned event, but assigns nobody.
			title = card + ": " + cmp.Or(textOf(evt, "title"), rule)
		} else if i >= addressed && notifType == dnotification.EventAssigned && card != "" {
			title = card + " has new assignees" // the rest only watch the card
		}
		err := devent.Part(ctx, recipient, func(ctx context.Context) error {
			return s.notify(ctx, message{
				id: appid.NewID(), tenantID: tenantID, recipient: recipient,
				eventType: eventType, notifType: notifType, title: title, body: bodyFor(eventType, evt),
				resourceType: resourceType, resourceID: resourceID,
			})
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// message is one notification for one recipient. Its id identifies both the
// inbox row and the email delivery; storing the same id again does nothing.
type message struct {
	id, tenantID, recipient  string
	eventType, notifType     string
	title, body              string
	resourceType, resourceID string
}

// notify stores a message on the channels the recipient's mutes, rules and
// preferences allow.
func (s *Service) notify(ctx context.Context, m message) error {
	// A mute or snooze on the task/thread suppresses every notification
	// type for that resource until it expires or is undone.
	muted, err := s.repo.ActiveMute(ctx, m.tenantID, m.recipient, m.resourceType, m.resourceID, clock.Now())
	if err != nil || muted {
		return err
	}
	if !wantsEvent(ctx, s.repo, m.tenantID, m.recipient, m.eventType) &&
		!wantsEvent(ctx, s.repo, m.tenantID, m.recipient, m.notifType) {
		return nil
	}
	inAppAllowed, err := preferenceAllows(ctx, s.repo, m.tenantID, m.recipient, m.notifType, dnotification.ChannelInApp)
	if err != nil {
		return err
	}
	if inAppAllowed {
		n := &dnotification.Notification{
			ID:           m.id,
			TenantID:     m.tenantID,
			RecipientID:  m.recipient,
			Channel:      dnotification.ChannelInApp,
			Type:         m.notifType,
			Title:        m.title,
			Body:         m.body,
			ResourceType: m.resourceType,
			ResourceID:   m.resourceID,
			CreatedAt:    clock.Now(),
		}
		if err := s.repo.CreateNotification(ctx, n); err != nil {
			return err
		}
	}
	// The email channel has its own opt-in and preferences; a recipient
	// who turned in-app off can still receive email and vice versa.
	return s.enqueueEmail(ctx, m.id, m.tenantID, m.recipient, m.eventType, m.notifType, m.title, m.body, m.resourceType, m.resourceID)
}

// deriveRecipients maps an event to its recipients, the notification type
// stored for them, and a human title. Mention notifications use the
// dedicated comment.mentioned type so the inbox can filter them apart from
// generic comment events.
func deriveRecipients(eventType string, evt map[string]any) ([]string, string, string) {
	switch eventType {
	case "task.assigned":
		// A new card names its audience, which leaves out who created it.
		if audience, ok := evt["recipient_ids"]; ok {
			return stringSlice(audience), dnotification.EventAssigned, "Task assigned to you"
		}
		return stringSlice(evt["assignee_ids"]), dnotification.EventAssigned, "Task assigned to you"
	case "task.cancelled":
		return notificationRecipients(evt), dnotification.EventCancelled, "Task cancelled"
	case "task.reopened":
		return notificationRecipients(evt), dnotification.EventReopened, "Task reopened"
	case "comment.created", "comment.mentioned":
		mentions := stringSlice(evt["mentions"])
		if len(mentions) > 0 {
			return mentions, dnotification.EventMentioned, "You were mentioned in a comment"
		}
		return nil, "", ""
	case "approval.requested":
		return stringSlice(evt["approvers"]), dnotification.EventApprovalReq, "Approval requested"
	default:
		return nil, "", ""
	}
}

// notificationRecipients resolves the audience of a cancellation/reopen
// event. Writers include the deduplicated list; older events fall back to
// the reporter and assignees carried in the payload.
func notificationRecipients(evt map[string]any) []string {
	if ids := stringSlice(evt["recipient_ids"]); len(ids) > 0 {
		return ids
	}
	ids := []string{}
	if reporter, ok := evt["reporter_id"].(string); ok && reporter != "" {
		ids = append(ids, reporter)
	}
	ids = append(ids, stringSlice(evt["assignee_ids"])...)
	return ids
}

func wantsEvent(ctx context.Context, repo Repository, tenantID, recipientID, eventType string) bool {
	rules, err := repo.ListRules(ctx, tenantID, recipientID)
	if err != nil || len(rules) == 0 {
		return true // default: deliver in-app
	}
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		if len(r.EventTypes) == 0 {
			return true
		}
		for _, t := range r.EventTypes {
			if t == eventType {
				return true
			}
		}
	}
	return false
}

// preferenceAllows applies the per-identity type/channel switches. With no
// stored preference the default is to deliver; an explicit disabled row wins.
func preferenceAllows(ctx context.Context, repo Repository, tenantID, recipientID, eventType string, channel dnotification.Channel) (bool, error) {
	prefs, err := repo.ListPreferences(ctx, tenantID, recipientID)
	if err != nil {
		return false, err
	}
	for _, p := range prefs {
		if p.Channel == channel && p.EventType == eventType {
			return p.Enabled, nil
		}
	}
	return true, nil
}

// bodyFor is the text that adds something to the title, if the event has one.
func bodyFor(eventType string, evt map[string]any) string {
	switch eventType {
	case "task.assigned", "approval.requested":
		return textOf(evt, "title")
	case "comment.created", "comment.mentioned":
		return storableText(textOf(evt, "body"), 140)
	case "task.cancelled":
		return storableText(textOf(evt, "reason"), 200)
	case "task.reopened":
		return storableText(textOf(evt, "note"), 200)
	}
	return ""
}

func textOf(evt map[string]any, key string) string {
	text, _ := evt[key].(string)
	return text
}

func stringSlice(v any) []string {
	switch arr := v.(type) {
	case []string:
		return arr
	case []any:
		out := make([]string, 0, len(arr))
		for _, item := range arr {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// API surface.

// requireIdentity resolves the authenticated identity and enforces that it
// belongs to tenantID. Personal resources (inbox, preferences, mutes) are
// always scoped to this identity; no endpoint accepts another id.
func requireIdentity(ctx context.Context, tenantID string) (appctx.IdentityContext, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return appctx.IdentityContext{}, apperrors.Unauthorized("authentication required")
	}
	if idn.TenantID != tenantID {
		return appctx.IdentityContext{}, apperrors.TenantMismatch("identity does not belong to tenant %s", tenantID)
	}
	return idn, nil
}

// requireConfigure authorizes tenant-level notification administration:
// webhooks, and notification rules that are not the caller's own.
func (s *Service) requireConfigure(ctx context.Context, tenantID, resourceType string) error {
	if _, err := requireIdentity(ctx, tenantID); err != nil {
		return err
	}
	return apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionConfigure, resourceType, tenantID)
}

// requireRecipient enforces that inbox operations are performed by, and for,
// the authenticated identity in its own tenant. Notifications are personal:
// no policy role grants access to someone else's inbox.
//
// It returns what the identity may read: messages about anything else are left
// out as if they did not exist.
func (s *Service) requireRecipient(ctx context.Context, tenantID, recipientID string) (dpolicy.ReadScope, error) {
	idn, err := requireIdentity(ctx, tenantID)
	if err != nil {
		return dpolicy.ReadScope{}, err
	}
	if idn.ID != recipientID {
		return dpolicy.ReadScope{}, apperrors.Forbidden("the inbox is scoped to the authenticated identity")
	}
	return s.enforcer.ReadScope(ctx, tenantID)
}

// mayReceive reports whether a recipient may read what a message is about now.
func (s *Service) mayReceive(ctx context.Context, tenantID, recipientID, resourceType, resourceID string) (bool, error) {
	scope, err := s.enforcer.ReadScope(apppolicy.AsRecipient(ctx, tenantID, recipientID), tenantID)
	if err != nil || scope.All {
		return err == nil, err
	}
	return s.repo.ReadableResource(ctx, tenantID, scope, resourceType, resourceID)
}

// List returns one page of an identity's notifications. The filter
// categories are all|unread|mentioned|assigned|review_requested.
func (s *Service) List(ctx context.Context, tenantID, recipientID string, filter dnotification.InboxFilter, page pagination.PageRequest) (pagination.Page[dnotification.Notification], error) {
	scope, err := s.requireRecipient(ctx, tenantID, recipientID)
	if err != nil {
		return pagination.Page[dnotification.Notification]{}, err
	}
	if !filter.Valid() {
		return pagination.Page[dnotification.Notification]{}, apperrors.Validation("unknown inbox filter %q", filter.Category)
	}
	items, total, err := s.repo.ListNotifications(ctx, tenantID, recipientID, filter, scope, page.Normalize())
	if err != nil {
		return pagination.Page[dnotification.Notification]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// Counts returns the unread and per-category totals for the identity.
func (s *Service) Counts(ctx context.Context, tenantID, recipientID string) (dnotification.InboxCounts, error) {
	scope, err := s.requireRecipient(ctx, tenantID, recipientID)
	if err != nil {
		return dnotification.InboxCounts{}, err
	}
	return s.repo.CountInbox(ctx, tenantID, recipientID, scope)
}

// MarkRead marks one notification read. The recipient scope is part of the
// update predicate, so a caller cannot touch another identity's inbox.
func (s *Service) MarkRead(ctx context.Context, tenantID, recipientID, notificationID string) error {
	scope, err := s.requireRecipient(ctx, tenantID, recipientID)
	if err != nil {
		return err
	}
	return s.repo.MarkRead(ctx, tenantID, recipientID, notificationID, scope, clock.Now())
}

// MarkAllRead marks every unread notification of the identity read and
// returns how many rows changed.
func (s *Service) MarkAllRead(ctx context.Context, tenantID, recipientID string) (int64, error) {
	scope, err := s.requireRecipient(ctx, tenantID, recipientID)
	if err != nil {
		return 0, err
	}
	return s.repo.MarkAllRead(ctx, tenantID, recipientID, scope, clock.Now())
}

// Groups aggregates the identity's notifications by resource (task/thread)
// so the inbox can render collapsible groups with their own unread counts.
func (s *Service) Groups(ctx context.Context, tenantID, recipientID string) ([]dnotification.InboxGroup, error) {
	scope, err := s.requireRecipient(ctx, tenantID, recipientID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListGroups(ctx, tenantID, recipientID, scope)
}

// MarkGroupRead marks every unread notification in one resource group read.
func (s *Service) MarkGroupRead(ctx context.Context, tenantID, recipientID, resourceType, resourceID string) (int64, error) {
	scope, err := s.requireRecipient(ctx, tenantID, recipientID)
	if err != nil {
		return 0, err
	}
	if resourceType == "" || resourceID == "" {
		return 0, apperrors.Validation("resource_type and resource_id are required")
	}
	return s.repo.MarkGroupRead(ctx, tenantID, recipientID, resourceType, resourceID, scope, clock.Now())
}

// Since returns the identity's notifications created at or after since in
// ascending order. It backs the live stream, which polls this method.
func (s *Service) Since(ctx context.Context, tenantID, recipientID string, since time.Time, limit int) ([]dnotification.Notification, error) {
	scope, err := s.requireRecipient(ctx, tenantID, recipientID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	return s.repo.ListSince(ctx, tenantID, recipientID, since, scope, limit)
}

type UpsertRuleInput struct {
	OwnerID    string                  `json:"owner_id"`
	EventTypes []string                `json:"event_types"`
	Channels   []dnotification.Channel `json:"channels"`
	Enabled    bool                    `json:"enabled"`
}

// UpsertRule stores a rule for the caller, or for another owner when the
// caller holds configure.
func (s *Service) UpsertRule(ctx context.Context, tenantID string, in UpsertRuleInput) (*dnotification.Rule, error) {
	idn, err := requireIdentity(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if in.OwnerID == "" {
		in.OwnerID = idn.ID
	}
	if in.OwnerID != idn.ID {
		if err := s.requireConfigure(ctx, tenantID, "notification_rule"); err != nil {
			return nil, err
		}
	}
	if len(in.Channels) == 0 {
		in.Channels = []dnotification.Channel{dnotification.ChannelInApp}
	}
	r := &dnotification.Rule{
		ID:         appid.NewID(),
		TenantID:   tenantID,
		OwnerID:    in.OwnerID,
		EventTypes: in.EventTypes,
		Channels:   in.Channels,
		Enabled:    in.Enabled,
		CreatedAt:  clock.Now(),
		UpdatedAt:  clock.Now(),
	}
	if err := s.repo.UpsertRule(ctx, r); err != nil {
		return nil, err
	}
	return r, nil
}

// DeleteRule removes one of the caller's rules. Any other rule id, whether it
// exists or not, needs configure.
func (s *Service) DeleteRule(ctx context.Context, tenantID, ruleID string) error {
	idn, err := requireIdentity(ctx, tenantID)
	if err != nil {
		return err
	}
	own, err := s.repo.ListRules(ctx, tenantID, idn.ID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(own, func(r dnotification.Rule) bool { return r.ID == ruleID }) {
		if err := s.requireConfigure(ctx, tenantID, "notification_rule"); err != nil {
			return err
		}
	}
	return s.repo.DeleteRule(ctx, tenantID, ruleID)
}

// ListRules returns the rules of one owner; reading another owner's rules
// needs configure.
func (s *Service) ListRules(ctx context.Context, tenantID, ownerID string) ([]dnotification.Rule, error) {
	idn, err := requireIdentity(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if ownerID != idn.ID {
		if err := s.requireConfigure(ctx, tenantID, "notification_rule"); err != nil {
			return nil, err
		}
	}
	return s.repo.ListRules(ctx, tenantID, ownerID)
}

// Webhooks are managed and delivered by the webhook channel in webhook.go.

// Preferences: per-identity switches by notification type and channel.

type PreferenceInput struct {
	EventType string                `json:"event_type"`
	Channel   dnotification.Channel `json:"channel"`
	Enabled   bool                  `json:"enabled"`
}

// ListPreferences returns the caller's stored preferences. Types without a
// row use the default (deliver).
func (s *Service) ListPreferences(ctx context.Context, tenantID string) ([]dnotification.Preference, error) {
	idn, err := requireIdentity(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListPreferences(ctx, tenantID, idn.ID)
}

// UpdatePreferences upserts a batch of switches for the caller and returns
// the resulting set.
func (s *Service) UpdatePreferences(ctx context.Context, tenantID string, in []PreferenceInput) ([]dnotification.Preference, error) {
	idn, err := requireIdentity(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	prefs := make([]*dnotification.Preference, 0, len(in))
	for _, p := range in {
		eventType := strings.TrimSpace(p.EventType)
		if eventType == "" {
			return nil, apperrors.Validation("event_type is required")
		}
		if len(eventType) > 120 {
			return nil, apperrors.Validation("event_type is too long")
		}
		if !dnotification.ValidChannel(p.Channel) {
			return nil, apperrors.Validation("unknown notification channel %q", p.Channel)
		}
		prefs = append(prefs, &dnotification.Preference{
			EventType: eventType,
			Channel:   p.Channel,
			Enabled:   p.Enabled,
			UpdatedAt: clock.Now(),
		})
	}
	err = s.repo.InTx(ctx, func(ctx context.Context) error {
		for _, pref := range prefs {
			if err := s.repo.UpsertPreference(ctx, tenantID, idn.ID, pref); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.repo.ListPreferences(ctx, tenantID, idn.ID)
}

// DeletePreference removes one switch, restoring the default.
func (s *Service) DeletePreference(ctx context.Context, tenantID, eventType string, channel dnotification.Channel) error {
	idn, err := requireIdentity(ctx, tenantID)
	if err != nil {
		return err
	}
	if eventType == "" {
		return apperrors.Validation("event_type is required")
	}
	if !dnotification.ValidChannel(channel) {
		return apperrors.Validation("unknown notification channel %q", channel)
	}
	return s.repo.DeletePreference(ctx, tenantID, idn.ID, eventType, channel)
}

// Mutes: suppress notifications for one task/thread, indefinitely or until a
// snooze deadline.

type MuteInput struct {
	ResourceType string     `json:"resource_type"`
	ResourceID   string     `json:"resource_id"`
	Until        *time.Time `json:"until"`
}

func (s *Service) ListMutes(ctx context.Context, tenantID string) ([]dnotification.Mute, error) {
	idn, err := requireIdentity(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListMutes(ctx, tenantID, idn.ID)
}

// MuteResource mutes (Until nil) or snoozes (Until set) a resource for the
// caller. Muting an already muted resource replaces its deadline.
func (s *Service) MuteResource(ctx context.Context, tenantID string, in MuteInput) (*dnotification.Mute, error) {
	idn, err := requireIdentity(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	resourceType := strings.TrimSpace(in.ResourceType)
	resourceID := strings.TrimSpace(in.ResourceID)
	if resourceType == "" || resourceID == "" {
		return nil, apperrors.Validation("resource_type and resource_id are required")
	}
	if in.Until != nil && !in.Until.After(clock.Now()) {
		return nil, apperrors.Validation("snooze deadline must be in the future")
	}
	m := &dnotification.Mute{
		ID:           appid.NewID(),
		TenantID:     tenantID,
		OwnerID:      idn.ID,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Until:        in.Until,
		CreatedAt:    clock.Now(),
	}
	if err := s.repo.UpsertMute(ctx, m); err != nil {
		return nil, err
	}
	return m, nil
}

// Unmute removes one of the caller's mutes by id.
func (s *Service) Unmute(ctx context.Context, tenantID, muteID string) error {
	idn, err := requireIdentity(ctx, tenantID)
	if err != nil {
		return err
	}
	return s.repo.DeleteMute(ctx, tenantID, idn.ID, muteID)
}
