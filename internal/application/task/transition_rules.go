package task

import (
	"context"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// SubjectResolver is the part of the policy engine that transition rules
// need. The enforcer implements it (application/policy.Service); with one
// that does not, a transition carrying rules is denied.
type SubjectResolver interface {
	ResolveSubject(ctx context.Context, res dpolicy.Resource) (dpolicy.Subject, error)
}

// transitionGate decides who may execute the transitions of one task, for the
// identity in ctx. It runs after the action permission (transition, archive or
// restore) and can only narrow it. Policy lookups are made once per gate.
//
// The system actor (configured automations) passes, as it does everywhere in
// the policy engine: it has no roles and is never an assignee, and configuring
// an automation needs the tenant-wide configure permission.
type transitionGate struct {
	s     *Service
	ctx   context.Context
	task  *dtask.Task
	perms map[string]dpolicy.Decision
	actor *dworkflow.RuleActor
}

func (s *Service) transitionGate(ctx context.Context, t *dtask.Task) *transitionGate {
	return &transitionGate{s: s, ctx: ctx, task: t, perms: map[string]dpolicy.Decision{}}
}

// permission asks the policy engine for one action on the task.
func (g *transitionGate) permission(action string) dpolicy.Decision {
	dec, ok := g.perms[action]
	if !ok {
		dec = g.s.enforcer.Authorize(g.ctx, action, "task", taskResource(g.task))
		if dec.Err != nil {
			dec.Reason = "the policy data could not be read"
		}
		g.perms[action] = dec
	}
	return dec
}

// check evaluates required_permissions, then rules, of one transition.
func (g *transitionGate) check(tr *dworkflow.Transition) dpolicy.Decision {
	if appctx.IsSystem(g.ctx) {
		return dpolicy.Decision{Allowed: true, Reason: "system actor"}
	}
	for _, perm := range tr.RequiredPermissions {
		if dec := g.permission(perm); !dec.Allowed {
			dec.Reason = "requires permission " + perm + ": " + dec.Reason
			return dec
		}
	}
	if len(tr.Rules) == 0 {
		return dpolicy.Decision{Allowed: true}
	}
	if g.actor == nil {
		resolver, ok := g.s.enforcer.(SubjectResolver)
		if !ok {
			return dpolicy.Decision{Reason: "transition rules cannot be evaluated"}
		}
		subject, err := resolver.ResolveSubject(g.ctx, taskResource(g.task))
		if err != nil {
			return dpolicy.Decision{Reason: "the policy data could not be read", Err: err}
		}
		g.actor = &dworkflow.RuleActor{
			RoleKeys:     subject.RoleKeys,
			Capabilities: subject.Capabilities,
			IsAssignee:   containsString(g.task.AssigneeIDs, subject.ID),
			IsReporter:   subject.ID == g.task.ReporterID,
		}
	}
	rd := dworkflow.EvaluateRules(tr.Rules, *g.actor)
	dec := dpolicy.Decision{Allowed: rd.Allowed, Reason: rd.Reason}
	if rd.Matched != "" {
		dec.MatchedRules = []string{rd.Matched}
	}
	return dec
}

// checkMove covers the operations that change state without naming a
// transition (cancel, reopen, restore, revert). When the workflow configures
// transitions between the two states, one of them must admit the caller, and
// its key is returned. Without one the operation's own permission is enough.
func (g *transitionGate) checkMove(wf *dworkflow.Definition, from, to string) (string, dpolicy.Decision) {
	return g.anyOf(wf, func(tr *dworkflow.Transition) bool { return tr.FromKey == from && tr.ToKey == to })
}

// checkRevert is checkMove for a revert, which may target any earlier state.
// If no transition joins the two states, the caller must be admitted by one
// that leads into the target, so an old history entry is no way around it.
func (g *transitionGate) checkRevert(wf *dworkflow.Definition, from, to string) (string, dpolicy.Decision) {
	for i := range wf.Document.Transitions {
		if tr := &wf.Document.Transitions[i]; tr.FromKey == from && tr.ToKey == to {
			return g.checkMove(wf, from, to)
		}
	}
	return g.anyOf(wf, func(tr *dworkflow.Transition) bool { return tr.ToKey == to })
}

// anyOf returns the first selected transition that admits the caller, or the
// first denial. Selecting none allows the move with an empty key.
func (g *transitionGate) anyOf(wf *dworkflow.Definition, selects func(*dworkflow.Transition) bool) (string, dpolicy.Decision) {
	key, denial := "", dpolicy.Decision{Allowed: true}
	for i := range wf.Document.Transitions {
		tr := &wf.Document.Transitions[i]
		if !selects(tr) {
			continue
		}
		dec := g.check(tr)
		if dec.Allowed {
			return tr.Key, dec
		}
		if denial.Allowed {
			key, denial = tr.Key, dec
		}
	}
	return key, denial
}

// transitionDenied turns a denial into the explainable Forbidden error, or
// returns nil when the decision allows.
func transitionDenied(key string, dec dpolicy.Decision) error {
	if dec.Allowed {
		return nil
	}
	matched := dec.MatchedRules
	if matched == nil {
		matched = []string{}
	}
	return apperrors.Forbidden("forbidden: transition %q: %s", key, dec.Reason).WithDetails(map[string]any{
		"transition_key": key, "reason": dec.Reason, "matched_rules": matched,
	})
}

// TransitionsFor lists the transitions of a task's current state and says, for
// each, whether the caller is allowed to execute it and why not. Denied
// transitions stay in the list. Guards, required fields and blocking
// dependencies are judged when the transition runs, not here.
func (s *Service) TransitionsFor(ctx context.Context, tenantID, taskID string) ([]AvailableTransition, error) {
	if _, ok := appctx.IdentityFrom(ctx); !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.repo.Get(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	wf, err := s.workflows.GetPublished(ctx, tenantID, t.WorkflowKey)
	if err != nil {
		return nil, err
	}
	gate := s.transitionGate(ctx, t)
	list := AvailableTransitions(wf, t)
	for i := range list {
		dec := gate.explain(wf, &list[i].Transition)
		list[i].Allowed = dec.Allowed
		if !dec.Allowed {
			list[i].DeniedReason = dec.Reason
		}
	}
	return list, nil
}

// explain predicts Transition's decision for one listed transition. The action
// permission comes first, so a caller outside the task's scope learns nothing
// about the rules.
func (g *transitionGate) explain(wf *dworkflow.Definition, tr *dworkflow.Transition) dpolicy.Decision {
	if !IsCancelledTask(wf, g.task) {
		if dec := g.permission(dpolicy.ActionTransition); !dec.Allowed {
			return dec
		}
		return g.check(tr)
	}
	// Leaving a cancelled card is a reopen. The "reopen" entry stands for the
	// reopen operation, which needs no transition permission.
	if tr.Key != "reopen" {
		if dec := g.permission(dpolicy.ActionTransition); !dec.Allowed {
			return dec
		}
	}
	if dec := g.permission(dpolicy.ActionRestore); !dec.Allowed {
		return dec
	}
	_, dec := g.checkMove(wf, g.task.StateKey, reopenDestination(wf, g.task, tr.Key))
	return dec
}
