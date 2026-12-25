package automation

import (
	"context"
	"errors"
	"strconv"
	"strings"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	didentity "github.com/kanbanos/platform/internal/domain/identity"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
)

// actionChecker is an executor that can tell in advance why an action would
// fail for the caller.
type actionChecker interface {
	Check(ctx context.Context, def *dautomation.Definition, action dautomation.Action) error
}

// checkActions refuses to save an enabled rule whose cards the caller could not
// create, or that names something which does not work now. A disabled rule does
// nothing, so its problems are only shown.
func (s *Service) checkActions(ctx context.Context, def *dautomation.Definition) error {
	if err := s.findUnmet(ctx, def); err != nil {
		return err
	}
	if def.Enabled && len(def.Unmet) > 0 {
		return apperrors.Validation("%s", def.Unmet[0])
	}
	checker, ok := s.executor.(actionChecker)
	if !ok || !def.Enabled {
		return nil
	}
	for i, action := range def.Actions {
		if err := checker.Check(ctx, def, action); err != nil {
			if code := apperrors.CodeOf(err); code != apperrors.CodeInternal {
				return apperrors.New(code, "actions[%d]: %s: %s", i, action.Type, messageOf(err))
			}
			return err
		}
	}
	return nil
}

func (e *executor) Check(ctx context.Context, def *dautomation.Definition, action dautomation.Action) error {
	if action.Type != dautomation.ActionCreateTask {
		return nil
	}
	card, err := e.automatedCard(ctx, def, action, true)
	if err != nil {
		return err
	}
	return e.tasks.CheckAutomatedCard(ctx, card)
}

// createTask creates the card once, however often the action is repeated: its ID
// comes from the rule and due time, or from the run that retries repeat.
func (e *executor) createTask(ctx context.Context, def *dautomation.Definition, action dautomation.Action, evt devent.Event) error {
	card, err := e.automatedCard(ctx, def, action, false)
	if err != nil {
		return err
	}
	origin, index := actionOrigin(evt)
	if strings.HasPrefix(evt.Type, scheduledEvent) {
		origin = evt.Type
	}
	card.Input.ID = appid.Derive("automation", def.ID, origin, strconv.Itoa(index))
	_, err = e.tasks.CreateAutomatedCard(ctx, card)
	return err
}

// automatedCard builds the card and checks that its people and tags are the
// tenant's. On save the people must also be active. Later somebody may leave,
// which is no reason to stop creating the card.
func (e *executor) automatedCard(ctx context.Context, def *dautomation.Definition, action dautomation.Action, saving bool) (apptask.AutomatedCard, error) {
	c, err := action.CreateTaskConfig()
	if err != nil {
		return apptask.AutomatedCard{}, apperrors.Validation("%s", err)
	}
	for _, identityID := range c.AssigneeIDs {
		person, err := e.identities.GetIdentity(ctx, def.TenantID, identityID)
		if apperrors.Is(err, apperrors.CodeNotFound) {
			return apptask.AutomatedCard{}, apperrors.Validation("assignee %s does not exist", identityID)
		}
		if err != nil {
			return apptask.AutomatedCard{}, err
		}
		if person.Type != didentity.TypeHuman || saving && person.Status != didentity.StatusActive {
			return apptask.AutomatedCard{}, apperrors.Validation("assignee %s is not an active person", identityID)
		}
	}
	for _, tag := range c.Tags {
		if err := e.tags.RequireTag(ctx, def.TenantID, tag); err != nil {
			return apptask.AutomatedCard{}, err
		}
	}
	card := apptask.AutomatedCard{TenantID: def.TenantID, WorkspaceID: def.WorkspaceID, Input: apptask.CreateInput{
		TemplateID: c.TemplateID, TypeKey: c.TypeKey, Title: c.Title, Description: c.Description,
		Priority: dtask.Priority(c.Priority), AssigneeIDs: c.AssigneeIDs, Tags: c.Tags, ReporterID: def.CreatedBy,
	}}
	if c.BoardID != "" {
		card.Input.BoardID = &c.BoardID
	}
	return card, nil
}

func messageOf(err error) string {
	var appErr *apperrors.AppError
	if errors.As(err, &appErr) {
		return appErr.Message
	}
	return err.Error()
}
