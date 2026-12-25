package task_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// grantEnforcer allows exactly the listed permissions.
type grantEnforcer []string

func (g grantEnforcer) Authorize(_ context.Context, action, _ string, _ dpolicy.Resource) dpolicy.Decision {
	for _, granted := range g {
		if granted == action {
			return dpolicy.Decision{Allowed: true}
		}
	}
	return dpolicy.Decision{Reason: "no role or rule grants " + action}
}

func runActions(granted grantEnforcer, configured string, actions ...dworkflow.PostTransitionAction) (*taskFixture, error) {
	f := newTaskFixture()
	seedTransitionTask(f)
	f.wf.def.Document.Transitions[0].AutomaticActions = json.RawMessage(configured)
	svc := apptask.NewService(f.repo, f.wf, f.types, granted, f.events, f.tx, nil)
	_, err := svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{TransitionKey: "finish", Actions: actions})
	return f, err
}

func assertNothingWritten(t *testing.T, f *taskFixture) {
	t.Helper()
	if f.tx.ran != 0 || len(f.events.published) != 0 || len(f.repo.comments) != 0 || len(f.repo.relationships) != 0 {
		t.Errorf("wrote before refusing: transactions=%d events=%d comments=%d links=%d",
			f.tx.ran, len(f.events.published), len(f.repo.comments), len(f.repo.relationships))
	}
}

func TestCallerActionsNeedTheirOwnPermission(t *testing.T) {
	for _, tc := range []struct {
		permission string
		action     dworkflow.PostTransitionAction
	}{
		{"assign", dworkflow.PostTransitionAction{Type: dworkflow.PostActionAssign, AssigneeIDs: []string{"u2"}}},
		{"edit", dworkflow.PostTransitionAction{Type: dworkflow.PostActionSetFields, Fields: map[string]any{"title": "New"}}},
		{"edit", dworkflow.PostTransitionAction{Type: dworkflow.PostActionAddTags, Tags: []string{"new"}}},
		{"edit", dworkflow.PostTransitionAction{Type: dworkflow.PostActionRemoveTags, Tags: []string{"old"}}},
		{"edit", dworkflow.PostTransitionAction{Type: dworkflow.PostActionCreateLink, ToTaskID: "task-2"}},
		{"comment", dworkflow.PostTransitionAction{Type: dworkflow.PostActionComment, Body: "note"}},
		{"comment", dworkflow.PostTransitionAction{Type: dworkflow.PostActionNotify, Recipients: []string{"u2"}, Title: "Hi"}},
	} {
		t.Run(string(tc.action.Type), func(t *testing.T) {
			// Everything but the needed permission is refused, with a reason.
			others := grantEnforcer{"view", "transition"}
			for _, p := range []string{"assign", "edit", "comment"} {
				if p != tc.permission {
					others = append(others, p)
				}
			}
			f, err := runActions(others, "", tc.action)
			if !apperrors.Is(err, apperrors.CodeForbidden) {
				t.Errorf("without %s: err = %v, want forbidden", tc.permission, err)
			} else if !strings.Contains(err.Error(), "actions[0] ("+string(tc.action.Type)+")") ||
				!strings.Contains(err.Error(), "grants "+tc.permission) {
				t.Errorf("reason does not name the action and permission: %v", err)
			}
			assertNothingWritten(t, f)

			if f, err = runActions(grantEnforcer{"transition", tc.permission}, "", tc.action); err != nil {
				t.Errorf("with %s: %v", tc.permission, err)
			} else if got := auditActions(f.events.published); len(got) != 1 {
				t.Errorf("applied actions = %v, want one", got)
			}

			// The workflow's published actions need only the transition.
			raw, _ := json.Marshal([]dworkflow.PostTransitionAction{tc.action})
			if f, err = runActions(grantEnforcer{"transition"}, string(raw)); err != nil {
				t.Errorf("configured action: %v", err)
			} else if got := auditActions(f.events.published); len(got) != 1 {
				t.Errorf("configured actions applied = %v, want one", got)
			}
		})
	}
}

func TestCallerActionsAreValidatedBeforeWriting(t *testing.T) {
	setFields := func(fields map[string]any) dworkflow.PostTransitionAction {
		return dworkflow.PostTransitionAction{Type: dworkflow.PostActionSetFields, Fields: fields}
	}
	link := func(to, linkType string) dworkflow.PostTransitionAction {
		return dworkflow.PostTransitionAction{Type: dworkflow.PostActionCreateLink, ToTaskID: to, LinkType: linkType}
	}
	all := grantEnforcer{"transition", "edit"}
	for name, actions := range map[string][]dworkflow.PostTransitionAction{
		"title is not text":          {setFields(map[string]any{"title": 7})},
		"title is too long":          {setFields(map[string]any{"title": strings.Repeat("x", 301)})},
		"attribute is not declared":  {setFields(map[string]any{"unknown": "x"})},
		"attribute has a wrong type": {setFields(map[string]any{"story_points": "many"})},
		"required attribute cleared": {setFields(map[string]any{"summary": ""})},
		"unknown link type":          {link("task-2", "made_up")},
		"link to itself":             {link("task-1", "")},
		"links that form a cycle":    {link("task-2", "blocks"), link("task-2", "depends_on")},
	} {
		t.Run(name, func(t *testing.T) {
			f, err := runActions(all, "", actions...)
			if !apperrors.Is(err, apperrors.CodeValidation) {
				t.Errorf("err = %v, want validation", err)
			}
			assertNothingWritten(t, f)
		})
	}

	t.Run("cycle with a configured link", func(t *testing.T) {
		f, err := runActions(all, `[{"type":"create_link","to_task_id":"task-2","link_type":"blocks"}]`, link("task-2", "depends_on"))
		if !apperrors.Is(err, apperrors.CodeValidation) {
			t.Errorf("err = %v, want validation", err)
		}
		assertNothingWritten(t, f)
	})
	t.Run("valid attributes do not need the required ones", func(t *testing.T) {
		if _, err := runActions(all, "", setFields(map[string]any{"story_points": 5, "title": "New"})); err != nil {
			t.Errorf("err = %v", err)
		}
	})
}

func (grantEnforcer) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}
