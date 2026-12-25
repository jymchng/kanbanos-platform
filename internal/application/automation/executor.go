package automation

import (
	"context"
	"encoding/json"
	"fmt"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	didentity "github.com/kanbanos/platform/internal/domain/identity"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
)

// TaskActions is what actions need from the task engine.
type TaskActions interface {
	Transition(ctx context.Context, tenantID, taskID string, in apptask.TransitionInput) (*dtask.Task, error)
	AssignUser(ctx context.Context, tenantID, taskID, identityID string) error
	AddSystemComment(ctx context.Context, tenantID, taskID, marker, body string) error
	CheckAutomatedCard(ctx context.Context, card apptask.AutomatedCard) error
	CreateAutomatedCard(ctx context.Context, card apptask.AutomatedCard) (*dtask.Task, error)
}

// TagActions is what actions need from the tag engine.
type TagActions interface {
	TagTarget(ctx context.Context, tenantID, tagKey, targetType, targetID string) error
	UntagTarget(ctx context.Context, tenantID, tagKey, targetType, targetID string) error
	RequireTag(ctx context.Context, tenantID, tagKey string) error
}

// NotificationActions is what actions need from the notification engine.
type NotificationActions interface {
	DispatchEvent(ctx context.Context, evt map[string]any, tenantID, eventType, resourceType, resourceID string) error
}

// IdentityReader looks up the person an action names.
type IdentityReader interface {
	GetIdentity(ctx context.Context, tenantID, identityID string) (*didentity.Identity, error)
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
	identities    IdentityReader
}

// NewExecutor builds the executor shared by every process that runs actions.
func NewExecutor(tasks TaskActions, tags TagActions, notifications NotificationActions, identities IdentityReader) ActionExecutor {
	return &executor{tasks: tasks, tags: tags, notifications: notifications, identities: identities}
}

// Execute performs one action or returns why it did not: an unsupported type,
// missing configuration and a missing card are all errors, so a run never
// reports success for an action that did nothing.
func (e *executor) Execute(ctx context.Context, def *dautomation.Definition, action dautomation.Action, evt devent.Event) error {
	if problem := action.Problem(); problem != "" {
		return apperrors.Validation("%s", problem)
	}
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
		_, err = e.tasks.Transition(systemUnlessCaller(ctx, evt.TenantID), evt.TenantID, evt.AggregateID,
			apptask.TransitionInput{TransitionKey: transitionKey, Note: action.ConfigString("note")})
		return err

	case dautomation.ActionAssignUser:
		identityID, err := cardAction(action, evt, "identity_id")
		if err != nil {
			return err
		}
		person, err := e.person(ctx, evt.TenantID, identityID)
		if err != nil {
			return err
		}
		return e.tasks.AssignUser(systemUnlessCaller(ctx, evt.TenantID), evt.TenantID, evt.AggregateID, person.ID)

	case dautomation.ActionCreateTask:
		return e.createTask(systemUnlessCaller(ctx, evt.TenantID), def, action, evt)

	case dautomation.ActionSendNotification:
		// Stale events set ActorID to an assignee; an explicit identity_id in
		// the action config wins when the rule targets someone specific.
		recipient := action.ConfigString("identity_id")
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
	return apperrors.Internal("action type %q is listed as supported but has no implementation", string(action.Type))
}

// systemUnlessCaller keeps an API caller's identity. The worker has none and
// changes cards as the automation system actor.
func systemUnlessCaller(ctx context.Context, tenantID string) context.Context {
	if _, ok := appctx.IdentityFrom(ctx); ok {
		return ctx
	}
	return appctx.WithIdentity(ctx, appctx.IdentityContext{ID: "automation", TenantID: tenantID, Type: appctx.ActorSystem})
}

// person returns an active human of the tenant. A card keeps whatever assignee
// ID it is given, so a wrong one must be refused here.
func (e *executor) person(ctx context.Context, tenantID, identityID string) (*didentity.Identity, error) {
	person, err := e.identities.GetIdentity(ctx, tenantID, identityID)
	if err != nil {
		return nil, err
	}
	if person.Type != didentity.TypeHuman || person.Status != didentity.StatusActive {
		return nil, apperrors.Validation("identity %s is not an active person", identityID)
	}
	return person, nil
}

// cardAction returns a setting of an action on a card, and checks that the
// event is about a card.
func cardAction(action dautomation.Action, evt devent.Event, key string) (string, error) {
	if evt.AggregateType != "task" || !appid.IsValid(evt.AggregateID) {
		return "", apperrors.Validation("%s action needs a card, but %s is not about one", action.Type, evt.Type)
	}
	return action.ConfigString(key), nil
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
