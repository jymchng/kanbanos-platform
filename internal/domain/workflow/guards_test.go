package workflow_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
)

func guard(t *testing.T, typ dworkflow.GuardType, field string, config any) dworkflow.Guard {
	t.Helper()
	g := dworkflow.Guard{Type: typ, Field: field}
	if config != nil {
		raw, err := json.Marshal(config)
		if err != nil {
			t.Fatalf("marshal guard config: %v", err)
		}
		g.Config = raw
	}
	return g
}

func baseContext() dworkflow.GuardContext {
	return dworkflow.GuardContext{
		TaskAttributes: map[string]any{
			"summary":        "fix the login bug",
			"story_points":   float64(3),
			"empty_string":   "",
			"nil_value":      nil,
			"artifact_url":   "https://artifacts.example.com/run-42",
			"blank_artifact": "",
		},
		Tags:            []string{"urgent", "backend"},
		ActorID:         "user-1",
		ActorIsAssignee: true,
		Artifacts:       []string{"run-42.log"},
	}
}

func TestGuardFieldExists(t *testing.T) {
	gc := baseContext()
	ok, reason := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardFieldExists, "summary", nil), gc)
	if !ok {
		t.Fatalf("field_exists with present field must pass, reason: %s", reason)
	}
	ok, reason = dworkflow.EvaluateGuard(guard(t, dworkflow.GuardFieldExists, "nonexistent", nil), gc)
	if ok {
		t.Fatalf("field_exists with missing field must fail")
	}
	if reason != "required field nonexistent is missing" {
		t.Fatalf("unexpected failure reason: %q", reason)
	}
}

func TestGuardFieldNotEmpty(t *testing.T) {
	cases := []struct {
		field  string
		wantOK bool
	}{
		{"summary", true},
		{"empty_string", false},
		{"nil_value", false},
		{"missing_field", false},
	}
	for _, tc := range cases {
		ok, reason := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardFieldNotEmpty, tc.field, nil), baseContext())
		if ok != tc.wantOK {
			t.Errorf("field_not_empty(%q) ok=%v reason=%q, want ok=%v", tc.field, ok, reason, tc.wantOK)
		}
	}
}

func TestGuardFieldEquals(t *testing.T) {
	cases := []struct {
		name   string
		field  string
		want   any
		attrs  map[string]any
		wantOK bool
	}{
		{"string match", "summary", "fix the login bug", nil, true},
		{"string mismatch", "summary", "something else", nil, false},
		{"number match", "story_points", 3, nil, true},
		{"number mismatch", "story_points", 5, nil, false},
		{"missing field", "ghost", "x", nil, false},
		{"number match against custom attrs", "count", 7, map[string]any{"count": float64(7)}, true},
		{"string mismatch against custom attrs", "count", "seven", map[string]any{"count": float64(7)}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gc := baseContext()
			if tc.attrs != nil {
				gc.TaskAttributes = tc.attrs
			}
			ok, reason := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardFieldEquals, tc.field, tc.want), gc)
			if ok != tc.wantOK {
				t.Fatalf("field_equals(%s=%v) ok=%v reason=%q, want ok=%v", tc.field, tc.want, ok, reason, tc.wantOK)
			}
			if !tc.wantOK && reason == "" {
				t.Fatalf("failure reason must not be empty")
			}
		})
	}
}

func TestGuardFieldNotEquals(t *testing.T) {
	gc := baseContext()
	// Differing value passes.
	if ok, reason := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardFieldNotEquals, "summary", "other"), gc); !ok {
		t.Fatalf("field_not_equals with differing value must pass, reason: %s", reason)
	}
	// Equal value fails.
	ok, reason := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardFieldNotEquals, "story_points", 3), gc)
	if ok {
		t.Fatalf("field_not_equals with equal value must fail")
	}
	if reason == "" {
		t.Fatalf("failure reason must not be empty")
	}
	// Missing field passes (nothing equals the forbidden value).
	if ok, _ := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardFieldNotEquals, "ghost", "x"), gc); !ok {
		t.Fatalf("field_not_equals with missing field must pass")
	}
}

func TestGuardTagPresent(t *testing.T) {
	gc := baseContext()
	if ok, reason := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardTagPresent, "", "urgent"), gc); !ok {
		t.Fatalf("tag_present with existing tag must pass, reason: %s", reason)
	}
	ok, reason := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardTagPresent, "", "customer-request"), gc)
	if ok {
		t.Fatalf("tag_present with missing tag must fail")
	}
	if reason != "missing required tag customer-request" {
		t.Fatalf("unexpected reason: %q", reason)
	}
}

func TestGuardApprovalCountMet(t *testing.T) {
	cases := []struct {
		name   string
		needed any
		done   int
		wantOK bool
	}{
		{"zero needed passes with zero done", 0, 0, true},
		{"zero needed passes with some done", 0, 3, true},
		{"done meets needed", 2, 2, true},
		{"done exceeds needed", 2, 5, true},
		{"done below needed", 2, 1, false},
		{"nothing done", 1, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gc := baseContext()
			gc.ApprovalsDone = tc.done
			gc.ApprovalsNeeded = tc.done
			ok, reason := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardApprovalCount, "", tc.needed), gc)
			if ok != tc.wantOK {
				t.Fatalf("approval_count_met(needed=%v done=%d) ok=%v reason=%q", tc.needed, tc.done, ok, reason)
			}
			if !tc.wantOK && reason == "" {
				t.Fatalf("failure reason must not be empty")
			}
		})
	}
}

func TestGuardSubtasksInState(t *testing.T) {
	cases := []struct {
		name   string
		target string
		states map[string]int
		wantOK bool
	}{
		{"no subtasks passes vacuously", "done", map[string]int{}, true},
		{"all done passes", "done", map[string]int{"done": 3}, true},
		{"mixed states fails", "done", map[string]int{"done": 1, "in_progress": 2}, false},
		{"one pending fails", "done", map[string]int{"done": 2, "pending": 1}, false},
		{"wrong target state fails", "review", map[string]int{"done": 2}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gc := baseContext()
			gc.SubtaskStates = tc.states
			ok, reason := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardSubtasksDone, "", tc.target), gc)
			if ok != tc.wantOK {
				t.Fatalf("subtasks_in_state(%v target=%s) ok=%v reason=%q", tc.states, tc.target, ok, reason)
			}
			if !tc.wantOK && reason == "" {
				t.Fatalf("failure reason must not be empty")
			}
		})
	}
}

func TestGuardActorIsAssignee(t *testing.T) {
	gc := baseContext()
	if ok, reason := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardActorIsAssignee, "", nil), gc); !ok {
		t.Fatalf("actor_is_assignee must pass for assignee, reason: %s", reason)
	}
	gc.ActorIsAssignee = false
	ok, reason := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardActorIsAssignee, "", nil), gc)
	if ok {
		t.Fatalf("actor_is_assignee must fail for non-assignee")
	}
	if reason != "actor must be an assignee" {
		t.Fatalf("unexpected reason: %q", reason)
	}
}

func TestGuardAgentArtifactPresent(t *testing.T) {
	gc := baseContext()
	// Field form: attribute present and non-empty (field name in Config).
	if ok, reason := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardAgentArtifact, "", "artifact_url"), gc); !ok {
		t.Fatalf("agent_artifact_present field form must pass, reason: %s", reason)
	}
	// Field form: attribute empty (the field name is carried in Config).
	ok, reason := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardAgentArtifact, "", "blank_artifact"), gc)
	if ok {
		t.Fatalf("agent_artifact_present with empty attribute must fail")
	}
	if reason != "agent artifact field blank_artifact is required" {
		t.Fatalf("unexpected reason: %q", reason)
	}
	// Field form: attribute missing.
	if ok, _ := dworkflow.EvaluateGuard(guard(t, dworkflow.GuardAgentArtifact, "", "missing"), gc); ok {
		t.Fatalf("agent_artifact_present with missing attribute must fail")
	}

	// Artifacts form (no configured field): uses context artifacts.
	withoutField := guard(t, dworkflow.GuardAgentArtifact, "", nil)
	if ok, reason := dworkflow.EvaluateGuard(withoutField, gc); !ok {
		t.Fatalf("artifacts form with artifacts must pass, reason: %s", reason)
	}
	gc.Artifacts = nil
	ok, reason = dworkflow.EvaluateGuard(withoutField, gc)
	if ok {
		t.Fatalf("artifacts form without artifacts must fail")
	}
	if reason != "at least one artifact is required" {
		t.Fatalf("unexpected reason: %q", reason)
	}
}

func TestUnknownGuardTypeFails(t *testing.T) {
	ok, reason := dworkflow.EvaluateGuard(dworkflow.Guard{Type: "run_arbitrary_code"}, baseContext())
	if ok {
		t.Fatalf("unknown guard type must fail")
	}
	if reason != "unknown guard type run_arbitrary_code" {
		t.Fatalf("unexpected reason: %q", reason)
	}
}

func TestGuardFailureReasonsAreHumanReadable(t *testing.T) {
	// Guards must produce actionable text (PRD 12.3 explainability).
	gc := baseContext()
	gc.ActorIsAssignee = false
	gc.ApprovalsDone = 1
	gc.SubtaskStates = map[string]int{"done": 1, "pending": 2}
	gc.Artifacts = nil

	checks := []struct {
		g      dworkflow.Guard
		phrase string
	}{
		{guard(t, dworkflow.GuardFieldExists, "ghost", nil), "ghost"},
		{guard(t, dworkflow.GuardFieldNotEmpty, "empty_string", nil), "empty_string"},
		{guard(t, dworkflow.GuardFieldEquals, "summary", "nope"), "summary"},
		{guard(t, dworkflow.GuardTagPresent, "", "missing-tag"), "missing-tag"},
		{guard(t, dworkflow.GuardApprovalCount, "", 3), "1/3"},
		{guard(t, dworkflow.GuardSubtasksDone, "", "done"), "2 subtasks not in state done"},
		{guard(t, dworkflow.GuardActorIsAssignee, "", nil), "assignee"},
		{guard(t, dworkflow.GuardAgentArtifact, "", nil), "artifact"},
	}
	for i, c := range checks {
		t.Run(fmt.Sprintf("reason_%d", i), func(t *testing.T) {
			ok, reason := dworkflow.EvaluateGuard(c.g, gc)
			if ok {
				t.Fatalf("expected failure")
			}
			if !strings.Contains(reason, c.phrase) {
				t.Fatalf("reason %q does not contain %q", reason, c.phrase)
			}
		})
	}
}
