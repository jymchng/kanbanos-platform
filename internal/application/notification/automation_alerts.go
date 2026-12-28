package notification

import (
	"context"
	"encoding/json"

	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	"github.com/kanbanos/platform/internal/shared/clock"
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

// DispatchAutomationAlert delivers an automation failure or recovery notice on
// the channels the rule configured. In-app and email reuse the existing
// notification preference plumbing; webhook goes through the delivery queue and
// endpoint event subscriptions. The notice is about the rule, so everybody the
// rule names gets it, but who may not read the card of the run is not told
// which run it was.
func (s *Service) DispatchAutomationAlert(ctx context.Context, alert dautomation.Alert) error {
	for _, recipient := range alert.Recipients {
		body := alert.Body + " " + alert.Link
		if alert.TaskID != "" {
			readable, err := s.mayReceive(ctx, alert.TenantID, recipient, "task", alert.TaskID)
			if err != nil {
				return err
			}
			if !readable {
				body = alert.RuleLink
			}
		}
		if hasChannel(alert.Channels, "in_app") {
			notification := &dnotification.Notification{
				ID:           appid.NewID(),
				TenantID:     alert.TenantID,
				RecipientID:  recipient,
				Channel:      dnotification.ChannelInApp,
				Type:         "automation_" + alert.Kind,
				Title:        alert.Title,
				Body:         body,
				ResourceType: "automation",
				ResourceID:   alert.AutomationID,
				CreatedAt:    clock.Now(),
			}
			if err := s.repo.CreateNotification(ctx, notification); err != nil {
				return err
			}
		}
		if hasChannel(alert.Channels, "email") {
			if err := s.enqueueEmail(ctx, appid.NewID(), alert.TenantID, recipient, "automation."+alert.Kind,
				"automation_"+alert.Kind, alert.Title, body,
				"automation", alert.AutomationID); err != nil {
				return err
			}
		}
	}
	if hasChannel(alert.Channels, "webhook") {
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
			ID:            appid.NewID(),
			TenantID:      alert.TenantID,
			Type:          "automation." + alert.Kind,
			AggregateType: "automation",
			AggregateID:   alert.AutomationID,
			ActorType:     "system",
			ActorID:       "automation",
			Payload:       payload,
			OccurredAt:    clock.Now(),
		})
	}
	return nil
}
