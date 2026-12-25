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
	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// recordingEngines notes every call and the identity it was made as.
type recordingEngines struct{ calls []string }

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
func (r *recordingEngines) AddSystemComment(ctx context.Context, _, _, marker, body string) error {
	return r.note(ctx, "comment %s %s", marker, body)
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
		{"comment", "create_comment", `{"body":"hi"}`, card, "comment [automation:rule:run-1:2] hi", ""},
		{"transition", "change_status", `{"transition_key":"start","note":"n"}`, card, "transition start n", ""},
		{"assign", "assign_user", `{"identity_id":"` + execPerson + `"}`, card, "assign " + execPerson, ""},
		{"notify the actor", "send_notification", ``, card, "notify [" + execActor + "] about task", ""},
		{"notify someone", "send_notification", `{"identity_id":"` + execPerson + `"}`, nobody, "notify [" + execPerson + "] about task", ""},
		{"notify without a card", "send_notification", ``, other, "notify [" + execActor + "] about agent_execution", ""},

		{"assign, nobody named", "assign_user", `{}`, card, "", "requires identity_id"},
		{"assign, not an ID", "assign_user", `{"identity_id":"bob"}`, card, "", "not an identity ID"},
		{"assign, unknown", "assign_user", `{"identity_id":"44444444-4444-4444-8444-444444444444"}`, card, "", "identity not found"},
		{"assign, agent", "assign_user", `{"identity_id":"` + execActor + `"}`, card, "", "not an active person"},
		{"assign, suspended", "assign_user", `{"identity_id":"` + execCard + `"}`, card, "", "not an active person"},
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
			exec := appautomation.NewExecutor(engines, engines, engines, engines)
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
		exec := appautomation.NewExecutor(engines, engines, engines, engines)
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
