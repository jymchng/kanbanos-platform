package automation

import (
	"context"
	"fmt"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	didentity "github.com/kanbanos/platform/internal/domain/identity"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
)

// AgentCheck tells whether a card of a type may be assigned to an agent.
type AgentCheck interface {
	CheckAssignable(ctx context.Context, tenantID, agentID, typeKey string) error
}

// assign adds the person or agent that the action names to the card.
func (e *executor) assign(ctx context.Context, def *dautomation.Definition, action dautomation.Action, evt devent.Event) error {
	identityID, err := cardAction(action, evt, "identity_id")
	if err != nil {
		return err
	}
	ctx = systemUnlessCaller(ctx, evt.TenantID)
	card, err := e.tasks.Get(ctx, evt.TenantID, evt.AggregateID)
	if err != nil {
		return err
	}
	if err := e.ownerMayAssign(ctx, def, card); err != nil {
		return err
	}
	if identityID == dautomation.AssignReporter {
		if identityID = card.ReporterID; !appid.IsValid(identityID) {
			return apperrors.Validation("the card has no reporter to assign")
		}
	}
	assignee, err := e.identities.GetIdentity(ctx, evt.TenantID, identityID)
	if err != nil && !apperrors.Is(err, apperrors.CodeNotFound) {
		return err
	}
	if problem := assigneeProblem(identityID, assignee); problem != "" {
		return apperrors.Validation("%s", problem)
	}
	if assignee.Type == didentity.TypeAgent {
		if err := e.agents.CheckAssignable(ctx, evt.TenantID, identityID, card.TypeKey); err != nil {
			return err
		}
	}
	return e.tasks.AssignUser(ctx, evt.TenantID, evt.AggregateID, identityID)
}

// ownerMayAssign checks that the rule's owner may assign the card. The worker
// acts as the system, which may do anything. A rule that the system created has
// no owner to check.
func (e *executor) ownerMayAssign(ctx context.Context, def *dautomation.Definition, card *dtask.Task) error {
	owner := def.Owner()
	if !appid.IsValid(owner) {
		return nil
	}
	person, err := e.identities.GetIdentity(ctx, card.TenantID, owner)
	if err != nil && !apperrors.Is(err, apperrors.CodeNotFound) {
		return err
	}
	if err != nil || person.Status != didentity.StatusActive {
		return apperrors.Forbidden("the rule's owner %s is not active; somebody who may assign cards has to save the rule", owner)
	}
	ownerCtx := appctx.WithIdentity(ctx, appctx.IdentityContext{ID: person.ID, TenantID: card.TenantID, Type: appctx.ActorType(person.Type)})
	if err := apppolicy.Require(ownerCtx, e.policies, dpolicy.ActionAssign, apptask.ResourceOf(card)); err != nil {
		return apperrors.New(apperrors.CodeOf(err), "the rule's owner %s may not assign this card: %s", owner, messageOf(err))
	}
	return nil
}

// assigneeProblem says why nobody can assign a card to the identity, which is
// nil if it does not exist, or returns "".
func assigneeProblem(identityID string, assignee *didentity.Identity) string {
	switch {
	case assignee == nil:
		return fmt.Sprintf("identity %s does not exist", identityID)
	case assignee.Type != didentity.TypeHuman && assignee.Type != didentity.TypeAgent:
		return fmt.Sprintf("identity %s is neither a person nor an agent", identityID)
	case assignee.Status != didentity.StatusActive:
		return fmt.Sprintf("%s (%s) is not active", assignee.DisplayName, identityID)
	}
	return ""
}

// Problem says why an assign_user action would fail for any card, or returns "".
func (e *executor) Problem(ctx context.Context, def *dautomation.Definition, action dautomation.Action) (string, error) {
	identityID := action.ConfigString("identity_id")
	if action.Type != dautomation.ActionAssignUser || !appid.IsValid(identityID) {
		return "", nil
	}
	assignee, err := e.identities.GetIdentity(ctx, def.TenantID, identityID)
	if err != nil && !apperrors.Is(err, apperrors.CodeNotFound) {
		return "", err
	}
	if problem := assigneeProblem(identityID, assignee); problem != "" {
		return "assign_user action: " + problem, nil
	}
	return "", nil
}
