package task_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
)

type fakeNotifier struct {
	recipients []string
	title      string
	body       string
}

func (f *fakeNotifier) NotifyTask(_ context.Context, _ string, recipients []string,
	title, body, _, _ string) error {
	f.recipients = append(f.recipients, recipients...)
	f.title, f.body = title, body
	return nil
}

func auditActions(events []devent.Event) []string {
	var out []string
	for _, evt := range events {
		if evt.Type != devent.TypeTaskPostAction {
			continue
		}
		var payload struct {
			Action string `json:"action"`
		}
		_ = json.Unmarshal(evt.Payload, &payload)
		out = append(out, payload.Action)
	}
	return out
}

func seedTransitionTask(f *taskFixture) {
	f.repo.created = []*dtask.Task{{
		ID: "task-1", TenantID: "t1", WorkspaceID: "w1", TypeKey: "task",
		WorkflowKey: "software_dev", WorkflowVersion: 3, StateKey: "backlog",
		Version: 1, Title: "Original", Tags: []string{"old"},
		Attributes: json.RawMessage(`{"summary":"kept"}`),
	}}
}

func TestTransitionRunsPostActionsInOrder(t *testing.T) {
	f := newTaskFixture()
	seedTransitionTask(f)
	notifier := &fakeNotifier{}
	f.svc.SetNotifier(notifier)

	out, err := f.svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{
		TransitionKey: "finish",
		Actions: []dworkflow.PostTransitionAction{
			{Type: dworkflow.PostActionAssign, AssigneeIDs: []string{"u2"}},
			{Type: dworkflow.PostActionAddTags, Tags: []string{"urgent"}},
			{Type: dworkflow.PostActionRemoveTags, Tags: []string{"old"}},
			{Type: dworkflow.PostActionSetFields, Fields: map[string]any{
				"priority": "high", "title": "Renamed", "story_points": 5,
			}},
			{Type: dworkflow.PostActionComment, Body: "looks good"},
			{Type: dworkflow.PostActionNotify, Recipients: []string{"u3"}, Title: "Moved", Body: "to done"},
			{Type: dworkflow.PostActionCreateLink, ToTaskID: "task-2", LinkType: "blocks"},
		},
	})
	if err != nil {
		t.Fatalf("transition: %v", err)
	}
	if out.StateKey != "done" {
		t.Errorf("state = %q, want done", out.StateKey)
	}
	if len(out.AssigneeIDs) != 1 || out.AssigneeIDs[0] != "u2" {
		t.Errorf("assignees = %v", out.AssigneeIDs)
	}
	if len(out.Tags) != 1 || out.Tags[0] != "urgent" {
		t.Errorf("tags = %v, want [urgent]", out.Tags)
	}
	if out.Priority != dtask.PriorityHigh || out.Title != "Renamed" {
		t.Errorf("fields not applied: priority=%q title=%q", out.Priority, out.Title)
	}
	var attrs map[string]any
	if err := json.Unmarshal(out.Attributes, &attrs); err != nil {
		t.Fatalf("attributes: %v", err)
	}
	if attrs["summary"] != "kept" || attrs["story_points"] != float64(5) {
		t.Errorf("attributes = %v, want merged summary + story_points", attrs)
	}
	if len(f.repo.comments) != 1 || f.repo.comments[0].Body != "looks good" {
		t.Errorf("comments = %+v", f.repo.comments)
	}
	if len(f.repo.relationships) != 1 ||
		f.repo.relationships[0].ToTaskID != "task-2" ||
		f.repo.relationships[0].TypeKey != "blocks" {
		t.Errorf("relationships = %+v", f.repo.relationships)
	}
	if len(notifier.recipients) != 1 || notifier.recipients[0] != "u3" ||
		notifier.title != "Moved" || notifier.body != "to done" {
		t.Errorf("notifier = %+v", notifier)
	}
	want := []string{"assign", "add_tags", "remove_tags", "set_fields", "comment", "notify", "create_link"}
	got := auditActions(f.events.published)
	if len(got) != len(want) {
		t.Fatalf("audit actions = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("audit[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestTransitionPostActionFailureAborts(t *testing.T) {
	f := newTaskFixture()
	seedTransitionTask(f)
	f.repo.relationshipErr = errors.New("link target missing")

	_, err := f.svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{
		TransitionKey: "finish",
		Actions: []dworkflow.PostTransitionAction{
			{Type: dworkflow.PostActionAssign, AssigneeIDs: []string{"u2"}},
			{Type: dworkflow.PostActionCreateLink, ToTaskID: "missing"},
		},
	})
	if err == nil {
		t.Fatal("a failing action must fail the transition")
	}
	// The stored task is untouched: the service mutates a copy and the real
	// transaction would roll back the state update and the first action.
	stored := f.repo.created[0]
	if stored.StateKey != "backlog" || len(stored.AssigneeIDs) != 0 {
		t.Errorf("stored task changed despite the failure: %+v", stored)
	}
	if got := auditActions(f.events.published); len(got) != 1 || got[0] != "assign" {
		t.Errorf("audit after failure = %v, want only the first action", got)
	}
}

func TestTransitionRejectsInvalidActionBeforeWriting(t *testing.T) {
	f := newTaskFixture()
	seedTransitionTask(f)
	_, err := f.svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{
		TransitionKey: "finish",
		Actions:       []dworkflow.PostTransitionAction{{Type: dworkflow.PostActionNotify}},
	})
	if err == nil {
		t.Fatal("an invalid action must be rejected")
	}
	if stored := f.repo.created[0]; stored.StateKey != "backlog" {
		t.Errorf("invalid action changed the task: %+v", stored)
	}
}
