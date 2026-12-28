package task_test

import (
	"encoding/json"
	"slices"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dtask "github.com/kanbanos/platform/internal/domain/task"
)

// assigned returns the assignees and recipients of each task.assigned event.
func assigned(t *testing.T, events []devent.Event) (out [][2][]string) {
	t.Helper()
	for _, evt := range events {
		if evt.Type != devent.TypeTaskAssigned {
			continue
		}
		var payload struct {
			AssigneeIDs  []string `json:"assignee_ids"`
			RecipientIDs []string `json:"recipient_ids"`
		}
		if err := json.Unmarshal(evt.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		out = append(out, [2][]string{payload.AssigneeIDs, payload.RecipientIDs})
	}
	return out
}

func TestTriageAnnouncesOnlyNewAssignees(t *testing.T) {
	for name, tc := range map[string]struct{ had, assign, want []string }{
		"nobody before":     {nil, []string{"a", "b"}, []string{"a", "b"}},
		"one more":          {[]string{"a"}, []string{"a", "b"}, []string{"b"}},
		"the same":          {[]string{"a"}, []string{"a"}, nil},
		"somebody replaced": {[]string{"a"}, []string{"b"}, []string{"b"}},
	} {
		t.Run(name, func(t *testing.T) {
			card := pendingTask("task-1")
			card.AssigneeIDs = tc.had
			svc, _, events := triageFixture(card)
			batch, err := svc.Triage(identityCtx(), "t1", apptask.TriageInput{Action: dtask.TriageActionAssign, TaskIDs: []string{"task-1"}, AssigneeIDs: tc.assign})
			if err != nil || batch.Succeeded != 1 {
				t.Fatalf("triage = %+v, %v", batch, err)
			}
			got := assigned(t, events.published)
			if tc.want == nil && len(got) != 0 || tc.want != nil && (len(got) != 1 || !slices.Equal(got[0][0], tc.want)) {
				t.Errorf("task.assigned = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCreateAnnouncesAssignees(t *testing.T) {
	for name, tc := range map[string]struct{ assignees, recipients []string }{
		"nobody":                       {nil, nil},
		"the author":                   {[]string{"u1"}, []string{}},
		"the author and others, twice": {[]string{"u1", "u2", "u2", "u3"}, []string{"u2", "u3"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTaskFixture()
			in := createInput(json.RawMessage(`{"summary": "x"}`))
			in.AssigneeIDs = tc.assignees
			if _, err := f.svc.Create(identityCtx(), in); err != nil {
				t.Fatal(err)
			}
			if f.events.published[0].Type != devent.TypeTaskCreated {
				t.Errorf("first event = %s, want task.created", f.events.published[0].Type)
			}
			got := assigned(t, f.events.published)
			if tc.assignees == nil && len(got) != 0 ||
				tc.assignees != nil && (len(got) != 1 || !slices.Equal(got[0][0], tc.assignees) || !slices.Equal(got[0][1], tc.recipients)) {
				t.Errorf("task.assigned = %v, want %v for %v", got, tc.assignees, tc.recipients)
			}
		})
	}
}
