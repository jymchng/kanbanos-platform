package task_test

import (
	"encoding/json"
	"strings"
	"testing"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func templateInput() dtask.CardTemplateInput {
	active := true
	return dtask.CardTemplateInput{
		WorkspaceID: "w1", Name: "Bug report", Description: "Describe the defect.",
		TypeKey: "task", Priority: dtask.PriorityHigh,
		RequiredFields:     []string{"summary"},
		Checklist:          []string{"Reproduce", "Add regression test"},
		DefaultLabels:      []string{"bug", "triage"},
		DefaultAssigneeIDs: []string{"agent-1", "agent-1"},
		Attributes:         json.RawMessage(`{"summary":"from template","story_points":2}`),
		Active:             &active,
	}
}

func TestCardTemplateCRUDAndValidation(t *testing.T) {
	f := newTaskFixture()
	ctx := identityCtx()

	created, err := f.svc.CreateCardTemplate(ctx, "t1", templateInput())
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "Bug report" || !created.Active ||
		len(created.DefaultAssigneeIDs) != 1 || created.DefaultAssigneeIDs[0] != "agent-1" {
		t.Fatalf("created template = %+v", created)
	}
	list, err := f.svc.ListCardTemplates(ctx, "t1", "w1")
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if got, err := f.svc.GetCardTemplate(ctx, "t1", created.ID); err != nil || got.ID != created.ID {
		t.Fatalf("get = %+v, %v", got, err)
	}

	in := templateInput()
	in.Name = "Bug report v2"
	in.Priority = dtask.PriorityLow
	updated, err := f.svc.UpdateCardTemplate(ctx, "t1", created.ID, in)
	if err != nil || updated.Name != "Bug report v2" || updated.Priority != dtask.PriorityLow {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	if err := f.svc.DeleteCardTemplate(ctx, "t1", created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.GetCardTemplate(ctx, "t1", created.ID); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Fatalf("get after delete = %v", err)
	}

	bad := templateInput()
	bad.RequiredFields = []string{"not_in_schema"}
	if _, err := f.svc.CreateCardTemplate(ctx, "t1", bad); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("unknown required field err = %v", err)
	}
	bad = templateInput()
	bad.Checklist = []string{strings.Repeat("x", 201)}
	if _, err := f.svc.CreateCardTemplate(ctx, "t1", bad); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("long checklist err = %v", err)
	}
}

func TestCreateTaskFromTemplateSeedsFields(t *testing.T) {
	f := newTaskFixture()
	ctx := identityCtx()
	tmpl, err := f.svc.CreateCardTemplate(ctx, "t1", templateInput())
	if err != nil {
		t.Fatal(err)
	}

	in := createInput(json.RawMessage(`{"summary":"from input"}`))
	in.TemplateID = tmpl.ID
	in.TypeKey = ""
	in.Priority = ""
	created, err := f.svc.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if created.TypeKey != "task" || created.Priority != dtask.PriorityHigh {
		t.Fatalf("template type/priority not applied: %+v", created)
	}
	if len(created.Tags) != 2 || created.Tags[0] != "bug" || created.Tags[1] != "triage" {
		t.Fatalf("labels = %v", created.Tags)
	}
	if len(created.AssigneeIDs) != 1 || created.AssigneeIDs[0] != "agent-1" {
		t.Fatalf("assignees = %v", created.AssigneeIDs)
	}
	if !strings.Contains(created.Description, "### Checklist") ||
		!strings.Contains(created.Description, "- [ ] Reproduce") {
		t.Fatalf("checklist not seeded: %q", created.Description)
	}
	var attrs map[string]any
	_ = json.Unmarshal(created.Attributes, &attrs)
	if attrs["summary"] != "from input" || attrs["story_points"] != float64(2) {
		t.Fatalf("attributes = %v", attrs)
	}
}

func TestCreateTaskFromTemplateEnforcesRequiredField(t *testing.T) {
	f := newTaskFixture()
	ctx := identityCtx()
	in := templateInput()
	in.RequiredFields = []string{"story_points"}
	in.Attributes = json.RawMessage(`{"summary":"template"}`)
	tmpl, err := f.svc.CreateCardTemplate(ctx, "t1", in)
	if err != nil {
		t.Fatal(err)
	}
	create := createInput(json.RawMessage(`{"summary":"input"}`))
	create.TemplateID = tmpl.ID
	_, err = f.svc.Create(ctx, create)
	if !apperrors.Is(err, apperrors.CodeValidation) || !strings.Contains(err.Error(), "story_points") {
		t.Fatalf("err = %v, want required story_points", err)
	}
}

func TestCardTemplateBoardMustBelongToWorkspace(t *testing.T) {
	f := newTaskFixture()
	f.repo.boardWorkspaces = map[string]string{"board-1": "w1", "board-2": "w2"}
	in := templateInput()
	boardID := "board-1"
	in.BoardID = &boardID
	if _, err := f.svc.CreateCardTemplate(identityCtx(), "t1", in); err != nil {
		t.Fatalf("board in the same workspace: %v", err)
	}

	in.Name = "Wrong workspace"
	boardID = "board-2"
	in.BoardID = &boardID
	if _, err := f.svc.CreateCardTemplate(identityCtx(), "t1", in); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("board from another workspace: err = %v, want validation", err)
	}

	in.Name = "Unknown board"
	boardID = "missing"
	in.BoardID = &boardID
	if _, err := f.svc.CreateCardTemplate(identityCtx(), "t1", in); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("unknown board: err = %v, want validation", err)
	}
}
