// Package notification implements the notification engine (PRD 23):
// rule-based routing of domain events into in-app notifications.
package notification

import (
	"context"
	"encoding/json"
	"time"

	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// Repository abstracts notification persistence.
type Repository interface {
	CreateNotification(ctx context.Context, n *dnotification.Notification) error
	ListNotifications(ctx context.Context, tenantID, recipientID string, unreadOnly bool, page pagination.PageRequest) ([]dnotification.Notification, int64, error)
	MarkRead(ctx context.Context, tenantID, notificationID string, at time.Time) error

	UpsertRule(ctx context.Context, r *dnotification.Rule) error
	DeleteRule(ctx context.Context, tenantID, ruleID string) error
	ListRules(ctx context.Context, tenantID, ownerID string) ([]dnotification.Rule, error)

	UpsertWebhook(ctx context.Context, w *dnotification.WebhookEndpoint) error
	DeleteWebhook(ctx context.Context, tenantID, webhookID string) error
	ListWebhooks(ctx context.Context, tenantID string) ([]dnotification.WebhookEndpoint, error)
}

// Service implements notification use cases.
type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service { return &Service{repo: repo} }

// DispatchEvent routes one domain event to recipients according to their
// notification rules (PRD 23). Only the well-known recipient-derivable
// events are dispatched; other events are ignored.
func (s *Service) DispatchEvent(ctx context.Context, evt map[string]any, tenantID, eventType, resourceType, resourceID string) error {
	recipients, title := deriveRecipients(eventType, evt)
	if len(recipients) == 0 {
		return nil
	}
	for _, recipient := range recipients {
		if !wantsEvent(ctx, s.repo, tenantID, recipient, eventType) {
			continue
		}
		n := &dnotification.Notification{
			ID:           appid.NewID(),
			TenantID:     tenantID,
			RecipientID:  recipient,
			Channel:      dnotification.ChannelInApp,
			Type:         eventType,
			Title:        title,
			Body:         bodyFor(eventType, evt),
			ResourceType: resourceType,
			ResourceID:   resourceID,
			CreatedAt:    clock.Now(),
		}
		if err := s.repo.CreateNotification(ctx, n); err != nil {
			return err
		}
	}
	return nil
}

func deriveRecipients(eventType string, evt map[string]any) ([]string, string) {
	switch eventType {
	case "task.assigned":
		ids := stringSlice(evt["assignee_ids"])
		return ids, "Task assigned to you"
	case "comment.created", "comment.mentioned":
		mentions := stringSlice(evt["mentions"])
		if len(mentions) > 0 {
			return mentions, "You were mentioned in a comment"
		}
		return nil, ""
	case "approval.requested":
		ids := stringSlice(evt["approvers"])
		return ids, "Approval requested"
	default:
		return nil, ""
	}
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

func bodyFor(eventType string, evt map[string]any) string {
	switch eventType {
	case "task.assigned":
		if title, ok := evt["title"].(string); ok {
			return title
		}
	case "comment.created":
		if body, ok := evt["body"].(string); ok && len(body) > 140 {
			return body[:140]
		} else if ok {
			return body
		}
	}
	b, _ := json.Marshal(evt)
	s := string(b)
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func stringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// API surface.

func (s *Service) List(ctx context.Context, tenantID, recipientID string, unreadOnly bool, page pagination.PageRequest) (pagination.Page[dnotification.Notification], error) {
	items, total, err := s.repo.ListNotifications(ctx, tenantID, recipientID, unreadOnly, page.Normalize())
	if err != nil {
		return pagination.Page[dnotification.Notification]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

func (s *Service) MarkRead(ctx context.Context, tenantID, notificationID string) error {
	return s.repo.MarkRead(ctx, tenantID, notificationID, clock.Now())
}

type UpsertRuleInput struct {
	OwnerID    string                  `json:"owner_id"`
	EventTypes []string                `json:"event_types"`
	Channels   []dnotification.Channel `json:"channels"`
	Enabled    bool                    `json:"enabled"`
}

func (s *Service) UpsertRule(ctx context.Context, tenantID string, in UpsertRuleInput) (*dnotification.Rule, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if in.OwnerID == "" {
		in.OwnerID = idn.ID
	}
	if in.OwnerID != idn.ID {
		return nil, apperrors.Forbidden("notification preferences can only be managed for the authenticated identity")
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

func (s *Service) DeleteRule(ctx context.Context, tenantID, ruleID string) error {
	return s.repo.DeleteRule(ctx, tenantID, ruleID)
}

func (s *Service) ListRules(ctx context.Context, tenantID, ownerID string) ([]dnotification.Rule, error) {
	return s.repo.ListRules(ctx, tenantID, ownerID)
}

// Webhooks.

type UpsertWebhookInput struct {
	URL    string   `json:"url"`
	Events []string `json:"events"`
}

func (s *Service) UpsertWebhook(ctx context.Context, tenantID string, in UpsertWebhookInput) (*dnotification.WebhookEndpoint, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := validateURL(in.URL); err != nil {
		return nil, err
	}
	_ = idn
	w := &dnotification.WebhookEndpoint{
		ID:        appid.NewID(),
		TenantID:  tenantID,
		URL:       in.URL,
		Events:    in.Events,
		Active:    true,
		CreatedAt: clock.Now(),
		UpdatedAt: clock.Now(),
	}
	if err := s.repo.UpsertWebhook(ctx, w); err != nil {
		return nil, err
	}
	return w, nil
}

func validateURL(u string) error {
	if len(u) < 8 || !(len(u) > 7 && (u[:7] == "http://" || u[:8] == "https://")) {
		return apperrors.Validation("webhook URL must be an http(s) URL")
	}
	return nil
}

func (s *Service) ListWebhooks(ctx context.Context, tenantID string) ([]dnotification.WebhookEndpoint, error) {
	return s.repo.ListWebhooks(ctx, tenantID)
}

func (s *Service) DeleteWebhook(ctx context.Context, tenantID, webhookID string) error {
	return s.repo.DeleteWebhook(ctx, tenantID, webhookID)
}
