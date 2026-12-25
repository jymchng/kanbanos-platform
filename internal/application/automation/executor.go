package automation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
)

// TaskActions is what actions need from the task engine.
type TaskActions interface {
	Transition(ctx context.Context, tenantID, taskID string, in apptask.TransitionInput) (*dtask.Task, error)
	AddSystemComment(ctx context.Context, tenantID, taskID, marker, body string) error
}

// TagActions is what actions need from the tag engine.
type TagActions interface {
	TagTarget(ctx context.Context, tenantID, tagKey, targetType, targetID string) error
	UntagTarget(ctx context.Context, tenantID, tagKey, targetType, targetID string) error
}

// NotificationActions is what actions need from the notification engine.
type NotificationActions interface {
	DispatchEvent(ctx context.Context, evt map[string]any, tenantID, eventType, resourceType, resourceID string) error
}

// executor is the one ActionExecutor (PRD 22.4). The worker uses it for runs
// that events start, the API server for retries and replays.
//
// Actions run as the identity in ctx, and the services check its permissions.
// An API caller therefore acts with their own rights. The worker has no
// identity in ctx and acts as the system.
type executor struct {
	tasks         TaskActions
	tags          TagActions
	notifications NotificationActions
}

// NewExecutor builds the executor shared by every process that runs actions.
func NewExecutor(tasks TaskActions, tags TagActions, notifications NotificationActions) ActionExecutor {
	return &executor{tasks: tasks, tags: tags, notifications: notifications}
}

// Execute performs one action or returns why it did not: an unsupported type,
// missing configuration and a missing card are all errors, so a run never
// reports success for an action that did nothing.
func (e *executor) Execute(ctx context.Context, def *dautomation.Definition, action dautomation.Action, evt devent.Event) error {
	switch action.Type {
	case dautomation.ActionAddTag, dautomation.ActionRemoveTag:
		tagKey, err := cardAction(action, evt, "tag_key")
		if err != nil {
			return err
		}
		if action.Type == dautomation.ActionRemoveTag {
			return ignoreNotTagged(e.tags.UntagTarget(ctx, evt.TenantID, tagKey, "task", evt.AggregateID))
		}
		return e.tags.TagTarget(ctx, evt.TenantID, tagKey, "task", evt.AggregateID)

	case dautomation.ActionCreateComment:
		body, err := cardAction(action, evt, "body")
		if err != nil {
			return err
		}
		// The marker is derived from the original run and action index, so a
		// retry or replay of the same action recognizes its earlier comment.
		origin, index := actionOrigin(evt)
		marker := fmt.Sprintf("[automation:%s:%s:%d]", def.Key, origin, index)
		return e.tasks.AddSystemComment(ctx, evt.TenantID, evt.AggregateID, marker, body)

	case dautomation.ActionChangeState:
		transitionKey, err := cardAction(action, evt, "transition_key")
		if err != nil {
			return err
		}
		if _, ok := appctx.IdentityFrom(ctx); !ok {
			ctx = appctx.WithIdentity(ctx, appctx.IdentityContext{ID: "automation", TenantID: evt.TenantID, Type: appctx.ActorSystem})
		}
		_, err = e.tasks.Transition(ctx, evt.TenantID, evt.AggregateID,
			apptask.TransitionInput{TransitionKey: transitionKey, Note: configString(action, "note")})
		return err

	case dautomation.ActionSendNotification:
		// Stale events set ActorID to an assignee; an explicit identity_id in
		// the action config wins when the rule targets someone specific.
		recipient := configString(action, "identity_id")
		if recipient == "" {
			recipient = evt.ActorID
		}
		if !appid.IsValid(recipient) {
			return apperrors.Validation("send_notification has nobody to notify (%q is not an identity); set identity_id", recipient)
		}
		return e.notifications.DispatchEvent(ctx, map[string]any{
			"automation": def.Key, "title": def.Name, "assignee_ids": []any{recipient},
		}, evt.TenantID, devent.TypeTaskAssigned, evt.AggregateType, evt.AggregateID)
	}
	return apperrors.Validation("action type %q is not supported yet; nothing was done", string(action.Type))
}

// cardAction returns the setting an action on a card cannot do without, and
// checks that the event is about a card.
func cardAction(action dautomation.Action, evt devent.Event, key string) (string, error) {
	value := configString(action, key)
	if strings.TrimSpace(value) == "" {
		return "", apperrors.Validation("%s action requires %s", action.Type, key)
	}
	if evt.AggregateType != "task" || !appid.IsValid(evt.AggregateID) {
		return "", apperrors.Validation("%s action needs a card, but %s is not about one", action.Type, evt.Type)
	}
	return value, nil
}

func configString(action dautomation.Action, key string) string {
	var config map[string]any
	_ = json.Unmarshal(action.Config, &config)
	value, _ := config[key].(string)
	return value
}

// actionOrigin reads the idempotency identity executePlan adds to every action
// event: the original run and the action's definition index.
func actionOrigin(evt devent.Event) (origin string, index int) {
	var payload struct {
		Origin string `json:"_automation_origin"`
		Index  int    `json:"_automation_action"`
	}
	_ = json.Unmarshal(evt.Payload, &payload)
	if payload.Origin == "" {
		payload.Origin = "unknown"
	}
	return payload.Origin, payload.Index
}
