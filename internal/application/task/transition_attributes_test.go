package task_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dentity "github.com/kanbanos/platform/internal/domain/entity"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// newAttributeFixture is a card with stored attributes and a transition that
// requires pr_url and the undeclared sign_off. "member" may transition it but
// not edit it; "editor" may do both.
func newAttributeFixture() (*ruleFixture, *passthroughTx) {
	tr := finish()
	tr.RequiredFields = []string{"pr_url", "sign_off"}
	tr.Guards = []dworkflow.Guard{
		{Type: dworkflow.GuardFieldExists, Field: "legacy"},
		{Type: dworkflow.GuardFieldNotEmpty, Field: "labels"},
		{Type: dworkflow.GuardFieldNotEmpty, Field: "demo"}, // the type does not declare it
		{Type: dworkflow.GuardFieldEquals, Field: "points", Config: json.RawMessage(`3`)},
		{Type: dworkflow.GuardFieldNotEquals, Field: "summary", Config: json.RawMessage(`"tbd"`)},
		// Asking for the field and checking its value: the check wins.
		{Type: dworkflow.GuardFieldExists, Field: "verdict"},
		{Type: dworkflow.GuardFieldEquals, Field: "verdict", Config: json.RawMessage(`"pass"`)},
	}
	f := newRuleFixture("backlog", tr)
	f.repo.task.TypeKey = "task"
	// legacy is stored with a value its type no longer accepts.
	f.repo.task.Attributes = json.RawMessage(`{"sign_off":"alice","points":3,"labels":["a","b"],"legacy":"text","demo":"d","verdict":"pass"}`)
	types := &fakeTaskTypes{types: map[string]*dtask.TaskType{"task": {Key: "task", AttributeSchema: []dentity.AttributeDefinition{
		{Key: "summary", Type: dentity.TypeText, Required: true}, // the stored card does not have it
		{Key: "pr_url", Type: dentity.TypeURL},
		{Key: "points", Type: dentity.TypeInteger},
		{Key: "labels", Type: dentity.TypeMultiSel},
		{Key: "legacy", Type: dentity.TypeInteger},
		{Key: "verdict", Type: dentity.TypeText},
		{Key: "notes", Type: dentity.TypeText},
	}}}}
	tx := &passthroughTx{}
	f.svc = apptask.NewService(f.repo, f.wf, types, apppolicy.NewService(f.policy), &fakeEvents{}, tx, nil)
	return f, tx
}

func TestTransitionAttributes(t *testing.T) {
	const stored = `{"sign_off":"alice","points":3,"labels":["a","b"],"legacy":"text","demo":"d","verdict":"pass"}`
	for _, tc := range []struct {
		name, who, submitted string
		code                 apperrors.Code // empty: the transition succeeds
		message              string
		want                 string // attributes after success
	}{
		{name: "a required field needs only transition", who: "member", submitted: `{"pr_url":"https://x/1"}`,
			want: `{"pr_url":"https://x/1","sign_off":"alice","points":3,"labels":["a","b"],"legacy":"text","demo":"d","verdict":"pass"}`},
		{name: "a field_equals field needs edit", who: "member", submitted: `{"pr_url":"https://x/1","points":5}`,
			code: apperrors.CodeForbidden, message: `does not ask for attributes points, so changing them needs the edit permission`},
		{name: "another field needs edit", who: "member", submitted: `{"pr_url":"https://x/1","notes":"n"}`,
			code: apperrors.CodeForbidden, message: "attributes notes"},
		{name: "an editor may change another field", who: "editor", submitted: `{"pr_url":"https://x/1","notes":"n"}`,
			want: `{"pr_url":"https://x/1","sign_off":"alice","points":3,"labels":["a","b"],"legacy":"text","demo":"d","verdict":"pass","notes":"n"}`},
		{name: "fields of presence guards need only transition", who: "member",
			submitted: `{"pr_url":"https://x/1","legacy":7,"labels":["c"],"demo":"e"}`,
			want:      `{"pr_url":"https://x/1","sign_off":"alice","points":3,"labels":["c"],"legacy":7,"demo":"e","verdict":"pass"}`},
		{name: "wrong type in a presence guard field", who: "member", submitted: `{"pr_url":"https://x/1","labels":"c"}`,
			code: apperrors.CodeValidation, message: "attributes.labels"},
		{name: "a field_not_equals field needs edit", who: "member", submitted: `{"pr_url":"https://x/1","summary":"done"}`,
			code: apperrors.CodeForbidden, message: "attributes summary"},
		{name: "a value guard outweighs a presence guard", who: "member", submitted: `{"pr_url":"https://x/1","verdict":"fail"}`,
			code: apperrors.CodeForbidden, message: "attributes verdict"},
		{name: "unchanged fields need nothing, even invalid ones", who: "member",
			submitted: `{"pr_url":"https://x/1","points":3,"labels":["a","b"],"legacy":"text"}`,
			want:      `{"pr_url":"https://x/1","sign_off":"alice","points":3,"labels":["a","b"],"legacy":"text","demo":"d","verdict":"pass"}`},
		{name: "a required field the type does not declare", who: "member", submitted: `{"pr_url":"https://x/1","sign_off":"bob"}`,
			want: `{"pr_url":"https://x/1","sign_off":"bob","points":3,"labels":["a","b"],"legacy":"text","demo":"d","verdict":"pass"}`},
		{name: "wrong type in a required field", who: "member", submitted: `{"pr_url":7}`,
			code: apperrors.CodeValidation, message: "attributes.pr_url does not match declared type url"},
		{name: "wrong type in another field", who: "editor", submitted: `{"pr_url":"https://x/1","points":"many"}`,
			code: apperrors.CodeValidation, message: "attributes.points"},
		{name: "undeclared field", who: "editor", submitted: `{"pr_url":"https://x/1","typo":1}`,
			code: apperrors.CodeValidation, message: "attributes.typo is not defined"},
		{name: "authorization comes before validation", who: "member", submitted: `{"typo":1}`,
			code: apperrors.CodeForbidden, message: "attributes typo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tx := newAttributeFixture()
			var submitted map[string]any
			if err := json.Unmarshal([]byte(tc.submitted), &submitted); err != nil {
				t.Fatal(err)
			}
			_, err := f.svc.Transition(as(tc.who), "t1", "task-1", apptask.TransitionInput{TransitionKey: "finish", Attributes: submitted})
			want := tc.want
			if tc.code == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				want = stored
				if !apperrors.Is(err, tc.code) || !strings.Contains(err.Error(), tc.message) {
					t.Errorf("err = %v, want %s containing %q", err, tc.code, tc.message)
				}
				if tx.ran != 0 || f.repo.task.StateKey != "backlog" {
					t.Errorf("a refused transition wrote: transactions = %d, state = %q", tx.ran, f.repo.task.StateKey)
				}
			}
			var gotAttrs, wantAttrs map[string]any
			_ = json.Unmarshal(f.repo.task.Attributes, &gotAttrs)
			_ = json.Unmarshal([]byte(want), &wantAttrs)
			if !reflect.DeepEqual(gotAttrs, wantAttrs) {
				t.Errorf("attributes = %s, want %s", f.repo.task.Attributes, want)
			}
		})
	}
}

func TestTransitionRuleDenialComesBeforeAttributes(t *testing.T) {
	f, _ := newAttributeFixture()
	f.wf.def.Document.Transitions[0].Rules = []dworkflow.TransitionRule{allow(dworkflow.RuleRole, "lead")}
	_, err := f.svc.Transition(as("member"), "t1", "task-1", apptask.TransitionInput{
		TransitionKey: "finish", Attributes: map[string]any{"points": "many"}})
	f.wantDenied(t, err, "backlog", "allowed only for role lead")
}
