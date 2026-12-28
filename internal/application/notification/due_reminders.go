package notification

import (
	"context"
	"errors"
	"time"

	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dtask "github.com/kanbanos/platform/internal/domain/task"
)

// SendDueReminders tells the assignees of open cards that a card is due soon
// (dtask.DueSoon) or has become overdue (dtask.NewlyOverdue). It is safe to
// call repeatedly and from several workers: a reminder's id is derived from its
// kind, the card, the assignee and the due date, so each is stored once. inTx
// makes the inbox row and the email of a reminder atomic. One reminder that
// fails is retried by the next call and does not stop the others.
func (s *Service) SendDueReminders(ctx context.Context, now time.Time, inTx func(context.Context, func(context.Context) error) error) error {
	soonFrom, soonUntil := dtask.DueSoon(now)
	overdueFrom, overdueUntil := dtask.NewlyOverdue(now)
	return errors.Join(
		s.sendDueReminders(ctx, dnotification.EventDueApproaching, "Task due soon", soonFrom, soonUntil, inTx),
		s.sendDueReminders(ctx, dnotification.EventDueExceeded, "Task overdue", overdueFrom, overdueUntil, inTx),
	)
}

func (s *Service) sendDueReminders(ctx context.Context, kind, title string, from, until time.Time, inTx func(context.Context, func(context.Context) error) error) error {
	due, err := s.repo.ListDueReminders(ctx, kind, from, until)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range due {
		err := inTx(ctx, func(ctx context.Context) error {
			card, err := s.cardName(ctx, r.TenantID, "task", r.TaskID)
			if err != nil {
				return err
			}
			return s.notify(ctx, message{
				id: r.ID, tenantID: r.TenantID, recipient: r.RecipientID,
				eventType: kind, notifType: kind,
				title: cardTitle(kind, card, title), body: r.TaskTitle,
				resourceType: "task", resourceID: r.TaskID,
			})
		})
		if err != nil {
			errs = append(errs, err)
			if ctx.Err() != nil {
				break
			}
		}
	}
	return errors.Join(errs...)
}
