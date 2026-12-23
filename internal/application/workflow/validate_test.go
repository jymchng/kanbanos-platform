package workflow_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dconfig "github.com/kanbanos/platform/internal/domain/configuration"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// softwareDevDocument mirrors the shape of the seeded acme software_dev
// workflow: several states across categories plus guarded transitions.
func softwareDevDocument() dworkflow.DefinitionDocument {
	return dworkflow.DefinitionDocument{
		Name:         "Software Development",
		Description:  "Default delivery pipeline",
		InitialState: "backlog",
		States: []dworkflow.State{
			{Key: "backlog", Label: "Backlog", Category: dworkflow.CategoryOpen, IsInitial: true, SortOrder: 1},
			{Key: "in_progress", Label: "In Progress", Category: dworkflow.CategoryActive, SortOrder: 2},
			{Key: "in_review", Label: "In Review", Category: dworkflow.CategoryActive, SortOrder: 3},
			{Key: "done", Label: "Done", Category: dworkflow.CategoryDone, IsTerminal: true, SortOrder: 4},
			{Key: "cancelled", Label: "Cancelled", Category: dworkflow.CategoryCancelled, IsTerminal: true, SortOrder: 5},
		},
		Transitions: []dworkflow.Transition{
			{Key: "start", FromKey: "backlog", ToKey: "in_progress", Label: "Start work"},
			{Key: "review", FromKey: "in_progress", ToKey: "in_review", Label: "Request review",
				RequiredFields: []string{"summary"}},
			{Key: "approve", FromKey: "in_review", ToKey: "done", Label: "Approve",
				Guards: []dworkflow.Guard{
					{Type: dworkflow.GuardApprovalCount, Config: json.RawMessage("1")},
					{Type: dworkflow.GuardTagPresent, Config: json.RawMessage(`"reviewed"`)},
				}},
			{Key: "cancel", FromKey: "backlog", ToKey: "cancelled", Label: "Cancel"},
		},
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

func hasIssue(issues []dconfig.Issue, path, code string) bool {
	for _, is := range issues {
		if is.Path == path && is.Code == code {
			return true
		}
	}
	return false
}

func findIssues(issues []dconfig.Issue, code string) []dconfig.Issue {
	var out []dconfig.Issue
	for _, is := range issues {
		if is.Code == code {
			out = append(out, is)
		}
	}
	return out
}

func TestValidateDefinitionDocumentValid(t *testing.T) {
	issues := appworkflow.ValidateDefinitionDocument(mustJSON(t, softwareDevDocument()))
	if len(issues) != 0 {
		t.Fatalf("valid document produced issues: %v", issues)
	}
}

func TestValidateDefinitionDocumentInvalidJSON(t *testing.T) {
	issues := appworkflow.ValidateDefinitionDocument(json.RawMessage("{not json"))
	if len(issues) != 1 || issues[0].Code != "invalid_json" || issues[0].Path != "$" {
		t.Fatalf("expected single invalid_json issue at $, got %v", issues)
	}
}

func TestValidateDefinitionDocumentDuplicateStateKey(t *testing.T) {
	doc := softwareDevDocument()
	doc.States = append(doc.States, dworkflow.State{Key: "in_progress", Label: "Duplicate", Category: dworkflow.CategoryActive})
	issues := appworkflow.ValidateDefinitionDocument(mustJSON(t, doc))
	dups := findIssues(issues, "duplicate")
	if len(dups) != 1 {
		t.Fatalf("expected exactly one duplicate issue, got %v", issues)
	}
	if !strings.Contains(dups[0].Path, "states") || !strings.Contains(dups[0].Path, ".key") {
		t.Errorf("duplicate issue path should point at the offending state key, got %q", dups[0].Path)
	}
	if !strings.Contains(dups[0].Message, "in_progress") {
		t.Errorf("duplicate message should name the key, got %q", dups[0].Message)
	}
}

func TestValidateDefinitionDocumentMissingInitial(t *testing.T) {
	doc := softwareDevDocument()
	for i := range doc.States {
		doc.States[i].IsInitial = false
	}
	issues := appworkflow.ValidateDefinitionDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.initial_state", "invalid") {
		t.Fatalf("expected 'exactly one state must be marked is_initial' issue, got %v", issues)
	}
}

func TestValidateDefinitionDocumentUnknownInitialState(t *testing.T) {
	doc := softwareDevDocument()
	doc.InitialState = "ghost_state"
	issues := appworkflow.ValidateDefinitionDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.initial_state", "unknown_reference") {
		t.Fatalf("expected unknown_reference for initial_state, got %v", issues)
	}
}

func TestValidateDefinitionDocumentUnknownTransitionEndpoint(t *testing.T) {
	doc := softwareDevDocument()
	doc.Transitions = append(doc.Transitions, dworkflow.Transition{Key: "leap", FromKey: "backlog", ToKey: "limbo"})
	issues := appworkflow.ValidateDefinitionDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.transitions[4].to", "unknown_reference") {
		t.Fatalf("expected unknown_reference at transitions[4].to, got %v", issues)
	}

	doc2 := softwareDevDocument()
	doc2.Transitions = append(doc2.Transitions, dworkflow.Transition{Key: "leap", FromKey: "nowhere", ToKey: "done"})
	issues2 := appworkflow.ValidateDefinitionDocument(mustJSON(t, doc2))
	if !hasIssue(issues2, "$.transitions[4].from", "unknown_reference") {
		t.Fatalf("expected unknown_reference at transitions[4].from, got %v", issues2)
	}
}

func TestValidateDefinitionDocumentDuplicateTransitionKey(t *testing.T) {
	doc := softwareDevDocument()
	doc.Transitions = append(doc.Transitions, dworkflow.Transition{Key: "start", FromKey: "in_progress", ToKey: "in_review"})
	issues := appworkflow.ValidateDefinitionDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.transitions[4].key", "duplicate") {
		t.Fatalf("expected duplicate transition key issue, got %v", issues)
	}
}

func TestValidateDefinitionDocumentUnknownGuardType(t *testing.T) {
	doc := softwareDevDocument()
	doc.Transitions[2].Guards = append(doc.Transitions[2].Guards,
		dworkflow.Guard{Type: "custom_js_eval"})
	issues := appworkflow.ValidateDefinitionDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.transitions[2].guards[2]", "unknown_guard") {
		t.Fatalf("expected unknown_guard issue, got %v", issues)
	}
	if !strings.Contains(findIssues(issues, "unknown_guard")[0].Message, "custom_js_eval") {
		t.Errorf("issue message should name the guard type, got %q", issues[0].Message)
	}
}

func TestValidateDefinitionDocumentZeroStates(t *testing.T) {
	doc := dworkflow.DefinitionDocument{Name: "Empty", InitialState: "backlog"}
	issues := appworkflow.ValidateDefinitionDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.states", "required") {
		t.Fatalf("expected required issue for zero states, got %v", issues)
	}
}

func TestValidateDefinitionDocumentTwoInitialStates(t *testing.T) {
	doc := softwareDevDocument()
	doc.States[0].IsInitial = true // already initial
	doc.States[1].IsInitial = true
	issues := appworkflow.ValidateDefinitionDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.initial_state", "invalid") {
		t.Fatalf("expected invalid issue for two initial states, got %v", issues)
	}
	if n := len(findIssues(issues, "invalid")); n != 1 {
		t.Fatalf("expected exactly one invalid issue, got %d in %v", n, issues)
	}
}

func TestValidateDefinitionDocumentSelfTransition(t *testing.T) {
	doc := softwareDevDocument()
	doc.Transitions = append(doc.Transitions, dworkflow.Transition{Key: "noop", FromKey: "done", ToKey: "done"})
	issues := appworkflow.ValidateDefinitionDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.transitions[4]", "self_transition") {
		t.Fatalf("expected self_transition issue, got %v", issues)
	}
}

func TestAllowedTransitionsFromState(t *testing.T) {
	doc := softwareDevDocument()
	def := &dworkflow.Definition{Key: "software_dev", Version: 1, Document: doc}
	fromBacklog := appworkflow.AllowedTransitions(def, "backlog")
	if len(fromBacklog) != 2 {
		t.Fatalf("expected 2 transitions from backlog, got %d", len(fromBacklog))
	}
	if len(appworkflow.AllowedTransitions(def, "done")) != 0 {
		t.Fatalf("terminal state should have no outgoing transitions")
	}
}

func TestValidateTransitionGuardsAndRequiredFields(t *testing.T) {
	def := &dworkflow.Definition{Key: "software_dev", Version: 1, Document: softwareDevDocument()}

	// Required field missing: a structured 4xx names every missing field.
	_, err := appworkflow.ValidateTransition(def, "in_progress", "review", dworkflow.GuardContext{TaskAttributes: map[string]any{}})
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperrors.CodeInvalidTransition {
		t.Fatalf("expected invalid-transition rejection, got %v", err)
	}
	if strings.Join(appErr.Details["missing_fields"].([]string), ",") != "summary" {
		t.Fatalf("missing_fields = %v, want [summary]", appErr.Details["missing_fields"])
	}

	// Guard failure on approve (0 approvals, tag missing).
	_, err = appworkflow.ValidateTransition(def, "in_review", "approve", dworkflow.GuardContext{TaskAttributes: map[string]any{}})
	if err == nil || !strings.Contains(err.Error(), "guard failed") {
		t.Fatalf("expected guard rejection, got %v", err)
	}

	// Passing guards selects the transition.
	gc := dworkflow.GuardContext{
		TaskAttributes:  map[string]any{"summary": "x"},
		Tags:            []string{"reviewed"},
		ApprovalsDone:   1,
		ApprovalsNeeded: 1,
	}
	tr, err := appworkflow.ValidateTransition(def, "in_review", "approve", gc)
	if err != nil {
		t.Fatalf("expected successful transition, got %v", err)
	}
	if tr.ToKey != "done" || tr.Key != "approve" {
		t.Fatalf("unexpected transition selected: %+v", tr)
	}

	// Unknown transition from state.
	_, err = appworkflow.ValidateTransition(def, "done", "approve", gc)
	if err == nil {
		t.Fatalf("expected invalid transition error from terminal state")
	}
}
