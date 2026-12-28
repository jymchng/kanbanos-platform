package notification

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	"github.com/kanbanos/platform/internal/shared/clock"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
)

func hasChannel(channels []string, want string) bool {
	for _, channel := range channels {
		if channel == want {
			return true
		}
	}
	return false
}

// alertHoldRecheck is how often a held alert is looked at again. Looking again
// instead of computing the end of quiet hours follows changes of the rule and
// of the clocks in its time zone.
const alertHoldRecheck = time.Minute

const alertConcurrency = 4

// AlertRepository is the queue of automation alerts, one delivery per
// recipient and channel.
type AlertRepository interface {
	CreateAlertDeliveries(ctx context.Context, deliveries []dautomation.AlertDelivery) error
	// ClaimAlertDeliveries leases due deliveries like ClaimEmailDeliveries.
	ClaimAlertDeliveries(ctx context.Context, now time.Time, limit int) ([]dautomation.AlertDelivery, error)
	// CompleteAlertDelivery records the outcome of a claimed delivery. It
	// reports false when another worker has claimed it since.
	CompleteAlertDelivery(ctx context.Context, d *dautomation.AlertDelivery, result AlertResult) (bool, error)
}

// AlertResult is what becomes of a claimed alert delivery.
type AlertResult struct {
	Status        dnotification.WebhookDeliveryStatus
	Attempts      int
	NextAttemptAt time.Time
	LastError     string
}

// DispatchAutomationAlert queues an automation failure or recovery notice for
// each recipient on the channels the rule configured, in the caller's
// transaction. DeliverDueAlerts sends them.
func (s *Service) DispatchAutomationAlert(ctx context.Context, alert dautomation.Alert) error {
	var deliveries []dautomation.AlertDelivery
	add := func(channel, recipient string) {
		deliveries = append(deliveries, dautomation.AlertDelivery{
			ID: appid.NewID(), Alert: alert, Channel: channel, Recipient: recipient,
			MaxAttempts: s.webhook.MaxAttempts, NextAttemptAt: clock.Now(),
		})
	}
	for _, channel := range []string{"in_app", "email"} {
		if hasChannel(alert.Channels, channel) {
			for _, recipient := range alert.Recipients {
				add(channel, recipient)
			}
		}
	}
	if hasChannel(alert.Channels, "webhook") {
		add("webhook", "")
	}
	return s.repo.CreateAlertDeliveries(ctx, deliveries)
}

// DeliverDueAlerts claims due automation alerts and sends them, like
// DeliverDueWebhooks. Email and webhooks go to their own queues, which send
// and retry them. It returns how many deliveries were processed.
func (s *Service) DeliverDueAlerts(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		limit = 20
	}
	claimed, err := s.repo.ClaimAlertDeliveries(ctx, clock.Now(), limit)
	if err != nil {
		return 0, err
	}
	return deliverEach(ctx, claimed, alertConcurrency, s.deliverOneAlert)
}

// deliverOneAlert sends one claimed alert, or puts it back while its rule is
// quiet. Sending only writes to the database, so it shares a transaction with
// its outcome and happens once.
func (s *Service) deliverOneAlert(ctx context.Context, d *dautomation.AlertDelivery) error {
	now := clock.Now()
	if d.Held(now) {
		return s.completeAlert(ctx, d, AlertResult{
			Status: dnotification.WebhookPending, Attempts: d.Attempts, NextAttemptAt: now.Add(alertHoldRecheck),
		})
	}
	attempts := d.Attempts + 1
	err := s.repo.InTx(ctx, func(ctx context.Context) error {
		mine, err := s.repo.CompleteAlertDelivery(ctx, d, AlertResult{
			Status: dnotification.WebhookDelivered, Attempts: attempts, NextAttemptAt: now,
		})
		if err != nil || !mine {
			return err
		}
		return s.sendAlert(ctx, d, now)
	})
	if err == nil {
		return nil
	}
	if deliveryStopped(ctx) {
		return errDeliveryStopped
	}
	result := AlertResult{Attempts: attempts, LastError: storableText(err.Error(), maxLastError), NextAttemptAt: now}
	if attempts >= d.MaxAttempts {
		result.Status = dnotification.WebhookDeadLetter
		slog.Error("automation alert given up", "tenant_id", d.Alert.TenantID, "automation_id", d.Alert.AutomationID,
			"run_id", d.Alert.RunID, "channel", d.Channel, "recipient", d.Recipient, "error", err)
	} else {
		result.Status = dnotification.WebhookRetrying
		result.NextAttemptAt = now.Add(s.backoff(attempts))
	}
	return s.completeAlert(ctx, d, result)
}

func (s *Service) completeAlert(ctx context.Context, d *dautomation.AlertDelivery, result AlertResult) error {
	ctx, cancel := recordContext(ctx)
	defer cancel()
	_, err := s.repo.CompleteAlertDelivery(ctx, d, result)
	return err
}

// sendAlert hands an alert to its channel. In-app and email reuse the existing
// notification preference plumbing; webhook goes through the delivery queue and
// endpoint event subscriptions. All of them carry the id of the delivery.
//
// The alert is about the rule, so everybody the rule names gets it, but a
// recipient who may not read the card of the run now is not told which run it
// was.
func (s *Service) sendAlert(ctx context.Context, d *dautomation.AlertDelivery, now time.Time) error {
	alert := d.Alert
	body := alert.Body + " " + alert.Link
	if d.Recipient != "" && alert.TaskID != "" {
		readable, err := s.mayReceive(ctx, alert.TenantID, d.Recipient, "task", alert.TaskID)
		if err != nil {
			return err
		}
		if !readable {
			body = alert.RuleLink
		}
	}
	switch d.Channel {
	case "in_app":
		return s.repo.CreateNotification(ctx, &dnotification.Notification{
			ID:           d.ID,
			TenantID:     alert.TenantID,
			RecipientID:  d.Recipient,
			Channel:      dnotification.ChannelInApp,
			Type:         "automation_" + alert.Kind,
			Title:        alert.Title,
			Body:         body,
			ResourceType: "automation",
			ResourceID:   alert.AutomationID,
			CreatedAt:    now,
		})
	case "email":
		return s.enqueueEmail(ctx, d.ID, alert.TenantID, d.Recipient, "automation."+alert.Kind,
			"automation_"+alert.Kind, alert.Title, body, "automation", alert.AutomationID)
	case "webhook":
		payload, _ := json.Marshal(map[string]any{
			"automation_id":        alert.AutomationID,
			"automation_key":       alert.AutomationKey,
			"run_id":               alert.RunID,
			"task_id":              alert.TaskID,
			"kind":                 alert.Kind,
			"link":                 alert.Link,
			"consecutive_failures": alert.ConsecutiveFailures,
		})
		return s.EnqueueWebhookEvent(ctx, devent.Event{
			ID:            d.ID,
			TenantID:      alert.TenantID,
			Type:          "automation." + alert.Kind,
			AggregateType: "automation",
			AggregateID:   alert.AutomationID,
			ActorType:     "system",
			ActorID:       "automation",
			Payload:       payload,
			OccurredAt:    now,
		})
	}
	return apperrors.Validation("unknown alert channel %q", d.Channel)
}
