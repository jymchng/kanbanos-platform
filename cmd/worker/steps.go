package main

import (
	"context"
	"encoding/json"
	"log/slog"

	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/eventsteps"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/shared/observability"
)

// newEventSteps lists what the worker does with an event. Each step writes only
// through its context, the event's transaction.
func newEventSteps(queue eventsteps.Queue, metrics *observability.Metrics, logger *slog.Logger,
	automations *appautomation.Service, notifications *appnotification.Service, agents *appagentevents.Dispatcher) *eventsteps.Handler {
	failed := func(ctx context.Context, f devent.StepFailure, givenUp bool, err error) {
		metrics.IncEventStepFailure(f.Step)
		if span, ok := ctx.Value(eventSpanKey{}).(*observability.Span); ok {
			span.RecordError(err)
		}
		logger.Error("event step failed", "step", f.Step, "part", f.Part, "event", f.Event.Type, "event_id", f.Event.ID,
			"tenant_id", f.Event.TenantID, "attempts", f.Attempts, "given_up", givenUp, "error", err)
	}
	return eventsteps.NewHandler(queue, failed,
		eventsteps.Step{Name: devent.StepAutomation, Run: automations.HandleEvent}, // PRD 22
		eventsteps.Step{Name: devent.StepNotification, Run: func(ctx context.Context, evt devent.Event) error { // PRD 23
			var payload map[string]any
			_ = json.Unmarshal(evt.Payload, &payload)
			return notifications.DispatchEvent(ctx, payload, evt.TenantID, evt.Type, evt.AggregateType, evt.AggregateID)
		}},
		// Only queues deliveries, startDelivery sends them (KOS-IMP-19).
		eventsteps.Step{Name: devent.StepWebhook, Run: func(ctx context.Context, evt devent.Event) error {
			return devent.Part(ctx, "", func(ctx context.Context) error { return notifications.EnqueueWebhookEvent(ctx, evt) })
		}},
		// KOS-IMP-28.
		eventsteps.Step{Name: devent.StepAgentEvents, Run: func(ctx context.Context, evt devent.Event) error {
			return devent.Part(ctx, "", func(ctx context.Context) error { return agents.Emit(ctx, evt) })
		}},
	)
}
