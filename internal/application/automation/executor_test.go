package automation_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	didentity "github.com/kanbanos/platform/internal/domain/identity"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// recordingEngines notes every call and the identity it was made as.
type recordingEngines struct {
	calls           []string
	lacksCapability bool
	denied          string
}

func (r *recordingEngines) note(ctx context.Context, format string, args ...any) error {
	idn, _ := appctx.IdentityFrom(ctx)
	r.calls = append(r.calls, fmt.Sprintf(format, args...)+" as "+string(idn.Type)+":"+idn.ID)
	return nil
}
func (r *recordingEngines) Transition(ctx context.Context, _, taskID string, in apptask.TransitionInput) (*dtask.Task, error) {
	return nil, r.note(ctx, "transition %s %s", in.TransitionKey, in.Note)
}
func (r *recordingEngines) AssignUser(ctx context.Context, _, _, identityID string) error {
	return r.note(ctx, "assign %s", identityID)
}

// Get returns a card reported by execPerson.
func (r *recordingEngines) Get(_ context.Context, tenantID, taskID string) (*dtask.Task, error) {
	return &dtask.Task{ID: taskID, TenantID: tenantID, TypeKey: "task", ReporterID: execPerson}, nil
}

// CheckAssignable accepts every agent for rules of an owner who is no agent.
func (r *recordingEngines) CheckAssignable(_ context.Context, _, agentID, _ string) error {
	if r.lacksCapability {
		return apperrors.Validation("agent %s lacks required capabilities", agentID)
	}
	return nil
}

// Authorize denies r.denied and allows everybody else.
func (r *recordingEngines) Authorize(ctx context.Context, action, _ string, _ dpolicy.Resource) dpolicy.Decision {
	idn, _ := appctx.IdentityFrom(ctx)
	return dpolicy.Decision{Allowed: r.denied == "" || idn.ID != r.denied, Reason: "no role grants " + action}
}

// GetIdentity knows execPerson, the agent execActor and a suspended execCard.
func (r *recordingEngines) GetIdentity(_ context.Context, _, identityID string) (*didentity.Identity, error) {
	person := &didentity.Identity{ID: identityID, Type: didentity.TypeHuman, Status: didentity.StatusActive}
	switch identityID {
	case execPerson:
	case execActor:
		person.Type = didentity.TypeAgent
	case execCard:
		person.Status = didentity.StatusSuspended
	default:
		return nil, apperrors.NotFound("identity not found")
	}
	return person, nil
}

// AddAutomationComment needs a caller, as the card's read scope does.
func (r *recordingEngines) AddAutomationComment(ctx context.Context, _, _ string, by dtask.CommentAutomation, body string) error {
	if _, ok := appctx.IdentityFrom(ctx); !ok {
		return apperrors.Unauthorized("authentication required")
	}
	return r.note(ctx, "comment by %s (%s) %s: %s", by.RuleName, by.RuleKey, by.Action, body)
}
func (r *recordingEngines) CheckAutomatedCard(context.Context, apptask.AutomatedCard) error {
	return nil
}
func (r *recordingEngines) CreateAutomatedCard(ctx context.Context, card apptask.AutomatedCard) (*dtask.Task, error) {
	return nil, r.note(ctx, "create %s %q reported by %s", card.Input.ID, card.Input.Title, card.Input.ReporterID)
}
func (r *recordingEngines) RequireTag(context.Context, string, string) error { return nil }
func (r *recordingEngines) TagTarget(ctx context.Context, _, tag, _, _ string) error {
	return r.note(ctx, "tag %s", tag)
}
func (r *recordingEngines) UntagTarget(ctx context.Context, _, tag, _, _ string) error {
	return r.note(ctx, "untag %s", tag)
}
func (r *recordingEngines) DispatchEvent(ctx context.Context, evt map[string]any, _, _, resourceType, _ string) error {
	return r.note(ctx, "notify %v about %s", evt["assignee_ids"], resourceType)
}

const (
	execCard   = "11111111-1111-4111-8111-111111111111"
	execPerson = "22222222-2222-4222-8222-222222222222"
	execActor  = "33333333-3333-4333-8333-333333333333"
)

func TestExecutorActsOrExplains(t *testing.T) {
	card := devent.Event{TenantID: "t1", Type: "task.transitioned", AggregateType: "task", AggregateID: execCard, ActorID: execActor,
		Payload: json.RawMessage(`{"_automation_origin":"run-1","_automation_action":2}`)}
	other := card
	other.AggregateType = "agent_execution"
	nobody := card
	nobody.ActorID = "automation"

	cases := []struct {
		name, action, config string
		evt                  devent.Event
		call, failure        string // exactly one is set
	}{
		{"add tag", "add_tag", `{"tag_key":"bug"}`, card, "tag bug", ""},
		{"remove tag", "remove_tag", `{"tag_key":"bug"}`, card, "untag bug", ""},
		{"comment", "create_comment", `{"body":"hi"}`, card, "comment by Rule (rule) run-1:2: hi", ""},
		{"transition", "change_status", `{"transition_key":"start","note":"n"}`, card, "transition start n", ""},
		{"assign", "assign_user", `{"identity_id":"` + execPerson + `"}`, card, "assign " + execPerson, ""},
		{"notify the actor", "send_notification", ``, card, "notify [" + execActor + "] about task", ""},
		{"notify someone", "send_notification", `{"identity_id":"` + execPerson + `"}`, nobody, "notify [" + execPerson + "] about task", ""},
		{"notify the reporter", "send_notification", `{"identity_id":"reporter"}`, nobody, "notify [" + execPerson + "] about task", ""},
		{"notify the reporter without a card", "send_notification", `{"identity_id":"reporter"}`, other, "", "needs a card"},
		{"notify without a card", "send_notification", ``, other, "notify [" + execActor + "] about agent_execution", ""},

		{"assign, nobody named", "assign_user", `{}`, card, "", "requires identity_id"},
		{"assign, not an ID", "assign_user", `{"identity_id":"bob"}`, card, "", "not an identity ID"},
		{"assign, unknown", "assign_user", `{"identity_id":"44444444-4444-4444-8444-444444444444"}`, card, "", "does not exist"},
		{"assign, agent", "assign_user", `{"identity_id":"` + execActor + `"}`, card, "assign " + execActor, ""},
		{"assign, reporter", "assign_user", `{"identity_id":"reporter"}`, card, "assign " + execPerson, ""},
		{"assign, suspended", "assign_user", `{"identity_id":"` + execCard + `"}`, card, "", "is not active"},
		{"add tag, no key", "add_tag", ``, card, "", "requires tag_key"},
		{"remove tag, wrong type", "remove_tag", `{"tag_key":7}`, card, "", "requires tag_key"},
		{"comment, blank", "create_comment", `{"body":" "}`, card, "", "requires body"},
		{"transition, no key", "change_status", `{}`, card, "", "requires transition_key"},
		{"not about a card", "add_tag", `{"tag_key":"bug"}`, other, "", "needs a card"},
		{"notify nobody", "send_notification", ``, nobody, "", "nobody to notify"},
	}
	for _, unsupported := range []dautomation.ActionType{
		dautomation.ActionUpdateEntity, dautomation.ActionAssignAgent,
		dautomation.ActionTriggerWebhook, dautomation.ActionStartAgentExec, dautomation.ActionRequestApproval, dautomation.ActionMoveEntity, "typo",
	} {
		cases = append(cases, struct {
			name, action, config string
			evt                  devent.Event
			call, failure        string
		}{string(unsupported), string(unsupported), `{}`, card, "", fmt.Sprintf("%q is not supported", unsupported)})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engines := &recordingEngines{}
			exec := appautomation.NewExecutor(engines, engines, engines, engines, engines, engines)
			err := exec.Execute(context.Background(), &dautomation.Definition{Key: "rule", Name: "Rule"},
				dautomation.Action{Type: dautomation.ActionType(tc.action), Config: json.RawMessage(tc.config)}, tc.evt)
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) || len(engines.calls) != 0 {
					t.Fatalf("err = %v, calls = %v, want a failure containing %q and no call", err, engines.calls, tc.failure)
				}
				return
			}
			if err != nil || len(engines.calls) != 1 || !strings.HasPrefix(engines.calls[0], tc.call+" as ") {
				t.Fatalf("err = %v, calls = %v, want %q", err, engines.calls, tc.call)
			}
		})
	}
}

// The worker has no identity and transitions cards as the system; an API
// caller's identity reaches every engine, so their permissions are checked.
func TestExecutorKeepsTheCallersIdentity(t *testing.T) {
	evt := devent.Event{TenantID: "t1", AggregateType: "task", AggregateID: execCard, ActorID: execActor}
	config := json.RawMessage(`{"identity_id":"` + execPerson + `","tag_key":"bug","body":"hi","transition_key":"start"}`)
	run := func(ctx context.Context) []string {
		engines := &recordingEngines{}
		exec := appautomation.NewExecutor(engines, engines, engines, engines, engines, engines)
		for _, action := range []dautomation.ActionType{dautomation.ActionChangeState, dautomation.ActionCreateComment, dautomation.ActionAssignUser, dautomation.ActionAddTag, dautomation.ActionRemoveTag} {
			if err := exec.Execute(ctx, &dautomation.Definition{}, dautomation.Action{Type: action, Config: config}, evt); err != nil {
				t.Fatal(err)
			}
		}
		return engines.calls
	}
	for _, call := range run(appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: "caller", TenantID: "t1", Type: appctx.ActorHuman})) {
		if !strings.HasSuffix(call, " as human:caller") {
			t.Errorf("API call ran %q, want the caller's identity", call)
		}
	}
	if got := run(context.Background())[0]; !strings.HasSuffix(got, " as system:automation") {
		t.Errorf("worker ran %q, want the automation system actor", got)
	}
}

func TestAssignFollowsThePoliciesOfItsOwner(t *testing.T) {
	card := devent.Event{TenantID: "t1", Type: "task.updated", AggregateType: "task", AggregateID: execCard}
	const owner, gone = "55555555-5555-4555-8555-555555555555", "66666666-6666-4666-8666-666666666666"
	for name, tc := range map[string]struct {
		engines    recordingEngines
		by, saved  string
		assignee   string
		wantReason string
	}{
		"owner may assign":           {by: execPerson, assignee: execActor},
		"created by the system":      {by: "system", assignee: execPerson},
		"owner may not assign":       {engines: recordingEngines{denied: execPerson}, by: execPerson, assignee: execActor, wantReason: "may not assign this card"},
		"last saver counts":          {engines: recordingEngines{denied: execActor}, by: execPerson, saved: execActor, assignee: execPerson, wantReason: execActor},
		"creator no longer counts":   {engines: recordingEngines{denied: execPerson}, by: execPerson, saved: execActor, assignee: execPerson},
		"owner suspended":            {by: execCard, assignee: execPerson, wantReason: "not active"},
		"owner deleted":              {by: gone, assignee: execPerson, wantReason: "not active"},
		"agent lacks a capability":   {engines: recordingEngines{lacksCapability: true}, by: execPerson, assignee: execActor, wantReason: "capabilities"},
		"people have no such check":  {engines: recordingEngines{lacksCapability: true}, by: execPerson, assignee: execPerson},
		"nobody has the assignee ID": {by: execPerson, assignee: owner, wantReason: "does not exist"},
	} {
		t.Run(name, func(t *testing.T) {
			engines := &tc.engines
			err := appautomation.NewExecutor(engines, engines, engines, engines, engines, engines).Execute(context.Background(),
				&dautomation.Definition{CreatedBy: tc.by, UpdatedBy: tc.saved},
				dautomation.Action{Type: dautomation.ActionAssignUser, Config: json.RawMessage(`{"identity_id":"` + tc.assignee + `"}`)}, card)
			if tc.wantReason != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantReason) || len(engines.calls) != 0 {
					t.Fatalf("err = %v, calls = %v, want a failure containing %q and no call", err, engines.calls, tc.wantReason)
				}
				return
			}
			if err != nil || len(engines.calls) != 1 || !strings.HasPrefix(engines.calls[0], "assign "+tc.assignee) {
				t.Fatalf("err = %v, calls = %v", err, engines.calls)
			}
		})
	}
}

func (*recordingEngines) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}
