package notification

import (
	"context"
	"fmt"

	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// maxCardTitle keeps a card's name short enough for an email subject.
const maxCardTitle = 120

// CardSource loads the card that a notification is about. The task repository
// implements it.
type CardSource interface {
	Get(ctx context.Context, tenantID, taskID string) (*dtask.Task, error)
}

// WithCards makes notifications name their card.
func WithCards(source CardSource) Option {
	return func(s *Service) { s.cards = source }
}

// cardName is "#12 Fix login", or "" when there is no such card. The name may be
// stored for any recipient: the inbox and the emails are limited to readable
// cards when they are read and sent.
func (s *Service) cardName(ctx context.Context, tenantID, resourceType, resourceID string) (string, error) {
	if s.cards == nil || resourceType != "task" || resourceID == "" {
		return "", nil
	}
	card, err := s.cards.Get(ctx, tenantID, resourceID)
	if apperrors.Is(err, apperrors.CodeNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	title := storableText(card.Title, maxCardTitle)
	if title != card.Title {
		title += "…"
	}
	return fmt.Sprintf("#%d %s", card.Number, title), nil
}

// cardTitle says what happened to a named card. Without a name, or for another
// kind of notification, the general title stays.
func cardTitle(notifType, card, general string) string {
	if card == "" {
		return general
	}
	switch notifType {
	case dnotification.EventAssigned:
		return card + " was assigned to you"
	case dnotification.EventCancelled:
		return card + " was cancelled"
	case dnotification.EventReopened:
		return card + " was reopened"
	case dnotification.EventMentioned:
		return "You were mentioned on " + card
	case dnotification.EventApprovalReq:
		return card + " needs your approval"
	case dnotification.EventDueApproaching:
		return card + " is due soon"
	case dnotification.EventDueExceeded:
		return card + " is overdue"
	}
	return card + ": " + general
}
