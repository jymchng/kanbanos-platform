package notification

import (
	"context"
	"errors"
	"time"

	dnotification "github.com/kanbanos/platform/internal/domain/notification"
)

// dueReminderWindow is how long before its due date a card is announced.
const dueReminderWindow = 24 * time.Hour

// SendDueReminders reminds the assignees of open cards that are due within
// dueReminderWindow. It is safe to call repeatedly and from several workers:
// a reminder's id is derived from the card, the assignee and the due date, so
// each is stored once. inTx makes the inbox row and the email of a reminder
// atomic. One reminder that fails is retried by the next call and does not
// stop the others.
func (s *Service) SendDueReminders(ctx context.Context, now time.Time, inTx func(context.Context, func(context.Context) error) error) error {
	due, err := s.repo.ListDueReminders(ctx, now, now.Add(dueReminderWindow))
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range due {
		err := inTx(ctx, func(ctx context.Context) error {
			return s.notify(ctx, message{
				id: r.ID, tenantID: r.TenantID, recipient: r.RecipientID,
				eventType: dnotification.EventDueApproaching, notifType: dnotification.EventDueApproaching,
				title: "Task due soon", body: r.TaskTitle,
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
