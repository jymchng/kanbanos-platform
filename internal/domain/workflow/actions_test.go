package workflow

import (
	"encoding/json"
	"testing"
)

func TestParsePostTransitionActions(t *testing.T) {
	raw := json.RawMessage(`[
		{"type":"assign","assignee_ids":["u1"]},
		{"type":"set_fields","fields":{"priority":"high","story_points":3}},
		{"type":"add_tags","tags":["urgent"]},
		{"type":"remove_tags","tags":["stale"]},
		{"type":"comment","body":"done"},
		{"type":"notify","recipients":["u2"],"title":"Moved"},
		{"type":"create_link","to_task_id":"task-2","link_type":"related_to"}
	]`)
	actions, err := ParsePostTransitionActions(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(actions) != 7 {
		t.Fatalf("actions = %d, want 7", len(actions))
	}
	if actions[0].Type != PostActionAssign || actions[6].LinkType != "related_to" {
		t.Errorf("order or fields changed: %+v", actions)
	}
}

func TestParsePostTransitionActionsEmpty(t *testing.T) {
	for _, raw := range []json.RawMessage{nil, json.RawMessage(`null`), json.RawMessage(`[]`)} {
		actions, err := ParsePostTransitionActions(raw)
		if err != nil || len(actions) != 0 {
			t.Errorf("%q: actions=%v err=%v", raw, actions, err)
		}
	}
}

func TestPostTransitionActionValidation(t *testing.T) {
	bad := []PostTransitionAction{
		{Type: "nope"},
		{Type: PostActionAssign},
		{Type: PostActionSetFields},
		{Type: PostActionAddTags},
		{Type: PostActionComment, Body: "   "},
		{Type: PostActionNotify, Recipients: []string{"u1"}},
		{Type: PostActionCreateLink},
	}
	for _, action := range bad {
		if err := action.Validate(); err == nil {
			t.Errorf("%+v should be invalid", action)
		}
	}
	if _, err := ParsePostTransitionActions(json.RawMessage(`[{"type":"assign"}]`)); err == nil {
		t.Error("a malformed array must fail as a whole")
	}
}
