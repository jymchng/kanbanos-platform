package automation_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// The catalog must not promise anything that has no code behind it.
func TestCatalogMatchesTheCode(t *testing.T) {
	// The worker's scans fire these, not HandleEvent.
	scanned := map[dautomation.TriggerType]bool{
		dautomation.TriggerTaskStale: true, dautomation.TriggerDueDateApproaching: true, dautomation.TriggerDueDateExceeded: true,
		dautomation.TriggerScheduled: true,
		// It needs boards; TestWIPLimitRules covers it.
		dautomation.TriggerWIPLimitExceeded: true,
	}
	events := []string{
		devent.TypeTaskCreated, devent.TypeTaskUpdated, devent.TypeTaskAssigned, devent.TypeTaskTransitioned, devent.TypeTaskArchived,
		devent.TypeAgentExecStarted, devent.TypeAgentExecCompleted, devent.TypeAgentExecFailed,
	}
	fires := func(trigger dautomation.TriggerType) bool {
		repo := &fakeAutoRepo{enabled: []dautomation.Definition{{ID: "a", TenantID: "t1", Key: "k", Enabled: true,
			Trigger: dautomation.TriggerSpec{Type: trigger}}}}
		svc := appautomation.NewService(repo, policytest.AllowAll{}, &fakeExecutor{})
		for _, eventType := range events {
			if err := svc.HandleEvent(context.Background(), devent.Event{TenantID: "t1", Type: eventType}); err != nil {
				t.Fatal(err)
			}
		}
		return len(repo.runOrder) > 0
	}
	catalog := dautomation.SupportedTypes()
	for _, trigger := range catalog.Triggers {
		if !scanned[trigger.Type] && !fires(trigger.Type) {
			t.Errorf("trigger %s is in the catalog, but no event fires it", trigger.Type)
		}
	}
	for _, trigger := range []dautomation.TriggerType{dautomation.TriggerWebhookReceived} {
		if fires(trigger) {
			t.Errorf("trigger %s fires, but is not in the catalog", trigger)
		}
	}

	for _, action := range catalog.Actions {
		config := map[string]any{}
		for _, field := range action.Config {
			config[field.Key] = execPerson
			if field.List {
				config[field.Key] = []string{execPerson}
			}
		}
		raw, _ := json.Marshal(config)
		engines := &recordingEngines{}
		err := appautomation.NewExecutor(engines, engines, engines, engines, engines, engines).Execute(context.Background(), &dautomation.Definition{},
			dautomation.Action{Type: action.Type, Config: raw}, devent.Event{TenantID: "t1", AggregateType: "task", AggregateID: execCard})
		if err != nil || len(engines.calls) != 1 {
			t.Errorf("action %s: err = %v, calls = %v, want it performed", action.Type, err, engines.calls)
		}
	}
}

func TestRulesThatCannotRunAreRefused(t *testing.T) {
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: "u1", TenantID: "t1", Type: appctx.ActorHuman})
	rule := func(trigger dautomation.TriggerType, action dautomation.ActionType, config string) appautomation.CreateInput {
		return appautomation.CreateInput{Key: "rule", Name: "Rule", Enabled: true, Trigger: dautomation.TriggerSpec{Type: trigger},
			Actions: []dautomation.Action{{Type: action, Config: json.RawMessage(config)}}}
	}
	onMove := dautomation.TriggerWorkflowTransition
	good := rule(onMove, dautomation.ActionAddTag, `{"tag_key":"bug"}`)
	stored := func(in appautomation.CreateInput) *fakeAutoRepo {
		return &fakeAutoRepo{enabled: []dautomation.Definition{{ID: "a1", TenantID: "t1", Key: in.Key, Name: in.Name,
			Enabled: true, Trigger: in.Trigger, Actions: in.Actions}}}
	}
	cases := []struct {
		name string
		in   appautomation.CreateInput
		want []string // empty means accepted
	}{
		{"supported", good, nil},
		{"assign_user", rule(onMove, dautomation.ActionAssignUser, `{"identity_id":"`+execPerson+`"}`), nil},
		{"notify after an agent run", rule(dautomation.TriggerAgentExecFailed, dautomation.ActionSendNotification, ``), nil},
		{"trigger that never fires", rule(dautomation.TriggerWebhookReceived, dautomation.ActionAddTag, `{"tag_key":"bug"}`), []string{`"webhook_received"`, "workflow_transition", "task_stale"}},
		{"action without code", rule(onMove, dautomation.ActionAssignAgent, `{}`), []string{"actions[0]", `"assign_agent"`, "change_status", "assign_user"}},
		{"missing config", rule(onMove, dautomation.ActionChangeState, `{}`), []string{"change_status", "transition_key"}},
		{"notify the reporter", rule(onMove, dautomation.ActionSendNotification, `{"identity_id":"reporter"}`), nil},
		{"reporter of no card", rule(dautomation.TriggerAgentExecFailed, dautomation.ActionSendNotification, `{"identity_id":"reporter"}`), []string{"needs a card", "agent_execution_failed"}},
		{"identity is not an ID", rule(onMove, dautomation.ActionSendNotification, `{"identity_id":"bob"}`), []string{"identity_id", "bob"}},
		{"card action without a card", rule(dautomation.TriggerAgentExecFailed, dautomation.ActionAddTag, `{"tag_key":"bug"}`), []string{"needs a card", "agent_execution_failed"}},
	}
	const cardConfig = `{"title":"Review","type_key":"task","board_id":"` + execCard + `"}`
	scheduled := func(config string, action dautomation.ActionType, actionConfig string) appautomation.CreateInput {
		in := rule(dautomation.TriggerScheduled, action, actionConfig)
		in.Trigger.Config = json.RawMessage(config)
		return in
	}
	const daily = `{"frequency":"daily","time":"09:00"}`
	conditional := scheduled(daily, dautomation.ActionCreateTask, cardConfig)
	conditional.Conditions = []dautomation.Condition{{Type: "field", Field: "title", Op: "not_empty"}}
	for name, tc := range map[string]struct {
		in   appautomation.CreateInput
		want []string
	}{
		"daily card":            {scheduled(daily, dautomation.ActionCreateTask, cardConfig), nil},
		"card on a move":        {rule(onMove, dautomation.ActionCreateTask, cardConfig), nil},
		"no schedule":           {scheduled(``, dautomation.ActionCreateTask, cardConfig), []string{"trigger scheduled", "frequency"}},
		"schedule never comes":  {scheduled(`{"frequency":"cron","cron":"0 0 30 2 *"}`, dautomation.ActionCreateTask, cardConfig), []string{"never comes"}},
		"schedule, conditions":  {conditional, []string{"conditions", "scheduled"}},
		"schedule moves card":   {scheduled(daily, dautomation.ActionAddTag, `{"tag_key":"bug"}`), []string{"needs a card"}},
		"schedule tells nobody": {scheduled(daily, dautomation.ActionSendNotification, `{}`), []string{"identity_id"}},
		"schedule, reporter":    {scheduled(daily, dautomation.ActionSendNotification, `{"identity_id":"reporter"}`), []string{"needs a card"}},
		"stale card":            {rule(dautomation.TriggerTaskStale, dautomation.ActionCreateTask, cardConfig), []string{"task_stale", "start the rule again"}},
		"card without title":    {rule(onMove, dautomation.ActionCreateTask, `{"type_key":"task","board_id":"`+execCard+`"}`), []string{"title"}},
		"card without board":    {rule(onMove, dautomation.ActionCreateTask, `{"title":"x","type_key":"task"}`), []string{"board_id"}},
		"card without type":     {rule(onMove, dautomation.ActionCreateTask, `{"title":"x","board_id":"`+execCard+`"}`), []string{"type_key"}},
		"card with a typo":      {rule(onMove, dautomation.ActionCreateTask, `{"titel":"x"}`), []string{`"titel"`}},
	} {
		cases = append(cases, struct {
			name string
			in   appautomation.CreateInput
			want []string
		}{name, tc.in, tc.want})
	}
	stale := func(config string) appautomation.CreateInput {
		in := rule(dautomation.TriggerTaskStale, dautomation.ActionAddTag, `{"tag_key":"old"}`)
		in.Trigger.Config = json.RawMessage(config)
		return in
	}
	for config, want := range map[string][]string{
		``: nil, `{}`: nil,
		`{"threshold":"36h","board_id":"` + execCard + `","state_keys":["ready"]}`: nil,
		`{"threshold":"3 days"}`: {"threshold", "3 days"},
		`{"threshold":"-1h"}`:    {"threshold", "positive"},
		`{"board_id":"main"}`:    {"board_id", "main"},
		`{"state_keys":"ready"}`: {"task_stale", "state_keys"},
	} {
		cases = append(cases, struct {
			name string
			in   appautomation.CreateInput
			want []string
		}{"stale config " + config, stale(config), want})
	}
	for config, want := range map[string][]string{
		``: nil, `{}`: nil,
		`{"board_id":"` + execCard + `","column_key":"doing"}`: nil,
		`{"board_id":"main"}`:    {"trigger wip_limit_exceeded", "main"},
		`{"column_key":"doing"}`: {"column_key", "board_id"},
	} {
		in := rule(dautomation.TriggerWIPLimitExceeded, dautomation.ActionAssignUser, `{"identity_id":"reporter"}`)
		in.Trigger.Config = json.RawMessage(config)
		cases = append(cases, struct {
			name string
			in   appautomation.CreateInput
			want []string
		}{"WIP config " + config, in, want})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, createErr := appautomation.NewService(&fakeAutoRepo{}, policytest.AllowAll{}, &fakeExecutor{}).Create(ctx, tc.in)
			_, updateErr := appautomation.NewService(stored(good), policytest.AllowAll{}, &fakeExecutor{}).Update(ctx, "t1", "a1", tc.in)
			for operation, err := range map[string]error{"create": createErr, "update": updateErr} {
				if len(tc.want) == 0 {
					if err != nil {
						t.Errorf("%s: %v", operation, err)
					}
					continue
				}
				if !apperrors.Is(err, apperrors.CodeValidation) {
					t.Errorf("%s = %v, want a validation error", operation, err)
					continue
				}
				for _, want := range tc.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("%s error %q does not mention %q", operation, err, want)
					}
				}
			}
		})
	}

	t.Run("an existing broken rule can only be saved as disabled", func(t *testing.T) {
		broken := rule(dautomation.TriggerWebhookReceived, dautomation.ActionAssignAgent, `{}`)
		update := func(change func(*appautomation.CreateInput)) error {
			in := broken
			change(&in)
			_, err := appautomation.NewService(stored(broken), policytest.AllowAll{}, &fakeExecutor{}).Update(ctx, "t1", "a1", in)
			return err
		}
		if err := update(func(in *appautomation.CreateInput) { in.Enabled = false }); err != nil {
			t.Errorf("disable: %v", err)
		}
		if err := update(func(*appautomation.CreateInput) {}); err == nil {
			t.Error("saving it enabled was accepted")
		}
		if err := update(func(in *appautomation.CreateInput) {
			in.Enabled = false
			in.Actions = []dautomation.Action{{Type: dautomation.ActionMoveEntity}}
		}); err == nil {
			t.Error("a new unsupported action was accepted because the rule is disabled")
		}
	})
}
