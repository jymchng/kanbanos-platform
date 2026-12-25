package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dentity "github.com/kanbanos/platform/internal/domain/entity"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// cardStore backs the real task service with one card.
type cardStore struct {
	apptask.Repository
	task dtask.Task
}

func (s *cardStore) Get(_ context.Context, _, taskID string) (*dtask.Task, error) {
	if taskID != s.task.ID && taskID != "task-2" {
		return nil, apperrors.NotFound("task not found")
	}
	cp := s.task
	return &cp, nil
}
func (s *cardStore) Update(_ context.Context, t *dtask.Task, _ int) error { s.task = *t; return nil }
func (s *cardStore) SubtaskStates(context.Context, string, string) (map[string]int, error) {
	return nil, nil
}
func (s *cardStore) ListAttachments(context.Context, string, string) ([]dtask.Attachment, error) {
	return nil, nil
}
func (s *cardStore) ListReviews(context.Context, string, string) ([]dtask.ReviewRequest, error) {
	return nil, nil
}

type cardWorkflows struct {
	apptask.WorkflowCoordinator
	def dworkflow.Definition
}

func (w *cardWorkflows) GetPublished(context.Context, string, string) (*dworkflow.Definition, error) {
	return &w.def, nil
}
func (w *cardWorkflows) ValidateTransition(def *dworkflow.Definition, state, key string, gc dworkflow.GuardContext) (*dworkflow.Transition, error) {
	return appworkflow.ValidateTransition(def, state, key, gc)
}
func (w *cardWorkflows) RecordTransition(context.Context, string, string, *dworkflow.Definition, string, string, string, string, string, string) error {
	return nil
}

type cardPorts struct{}

func (cardPorts) Get(context.Context, string, string) (*dtask.TaskType, error) {
	return &dtask.TaskType{Key: "task", AttributeSchema: []dentity.AttributeDefinition{{Key: "pr_url", Type: dentity.TypeURL}}}, nil
}
func (cardPorts) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: true}
}
func (cardPorts) Publish(context.Context, devent.Event) error { return nil }
func (cardPorts) InTx(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

// callTool runs one tools/call against a card in "doing" with the given
// transitions and returns the JSON-RPC response as a client decodes it.
func callTool(t *testing.T, store *cardStore, transitions []dworkflow.Transition, tool, args string) map[string]any {
	t.Helper()
	wf := &cardWorkflows{def: dworkflow.Definition{Key: "w", Version: 1, Document: dworkflow.DefinitionDocument{
		InitialState: "doing",
		States: []dworkflow.State{
			{Key: "doing", Category: dworkflow.CategoryActive}, {Key: "review", Category: dworkflow.CategoryActive},
			{Key: "dropped", Category: dworkflow.CategoryCancelled, IsTerminal: true},
			{Key: "done", Category: dworkflow.CategoryDone, IsTerminal: true},
		},
		Transitions: transitions,
	}}}
	svc := apptask.NewService(store, wf, cardPorts{}, cardPorts{}, cardPorts{}, cardPorts{}, nil)
	return rpcCall(t, NewServer(Deps{Tools: BuildTools(ToolDeps{Tasks: svc})}), tool, args)
}

func rpcCall(t *testing.T, srv *Server, tool, args string) map[string]any {
	t.Helper()
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: "atlas", TenantID: "t1", Type: appctx.ActorAgent})
	raw, err := json.Marshal(srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+args+`}}`)))
	if err != nil {
		t.Fatal(err)
	}
	var response map[string]any
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func newCard() *cardStore {
	return &cardStore{task: dtask.Task{ID: "task-1", TenantID: "t1", TypeKey: "task", StateKey: "doing", Version: 4}}
}

// wantFailure checks the parts of an error an agent recovers from.
func wantFailure(t *testing.T, response map[string]any, code, message string) map[string]any {
	t.Helper()
	rpcErr, _ := response["error"].(map[string]any)
	data, _ := rpcErr["data"].(map[string]any)
	if rpcErr["code"] != float64(codeInternalError) || data["code"] != code || !strings.Contains(rpcErr["message"].(string), message) {
		t.Fatalf("error = %v, want data.code %s and a message containing %q", response, code, message)
	}
	details, _ := data["details"].(map[string]any)
	return details
}

func TestTransitionTaskAcceptsAttributes(t *testing.T) {
	submit := []dworkflow.Transition{{Key: "submit", FromKey: "doing", ToKey: "review", RequiredFields: []string{"pr_url"}}}
	store := newCard()
	details := wantFailure(t, callTool(t, store, submit, "transition_task", `{"task_id":"task-1","transition_key":"submit"}`),
		"invalid_transition", `transition "submit" is missing required fields (invalid_transition)`)
	if !reflect.DeepEqual(details["missing_fields"], []any{"pr_url"}) {
		t.Errorf("details = %v, want missing_fields [pr_url]", details)
	}
	response := callTool(t, store, submit, "transition_task",
		`{"task_id":"task-1","transition_key":"submit","attributes":{"pr_url":"https://x/1"}}`)
	if response["error"] != nil || store.task.StateKey != "review" || string(store.task.Attributes) != `{"pr_url":"https://x/1"}` {
		t.Errorf("response = %v, state = %q, attributes = %s", response, store.task.StateKey, store.task.Attributes)
	}
}

func TestTransitionTaskRejectsArgumentsItWouldDrop(t *testing.T) {
	submit := []dworkflow.Transition{{Key: "submit", FromKey: "doing", ToKey: "review"}}
	store := newCard()
	details := wantFailure(t, callTool(t, store, submit, "transition_task",
		`{"task_id":"task-1","transition_key":"submit","fields":{"pr_url":"x"}}`), "validation_failed", "unknown arguments: fields")
	if !reflect.DeepEqual(details["unknown_arguments"], []any{"fields"}) {
		t.Errorf("details = %v", details)
	}
	wantFailure(t, callTool(t, store, submit, "transition_task",
		`{"task_id":"task-1","transition_key":"submit","attributes":"{\"pr_url\":\"x\"}"}`), "validation_failed", "attributes must be an object")
	if store.task.StateKey != "doing" {
		t.Errorf("a rejected call moved the card to %q", store.task.StateKey)
	}
}

func TestAvailableTransitionsListRequirements(t *testing.T) {
	response := callTool(t, newCard(), []dworkflow.Transition{
		{Key: "submit", FromKey: "doing", ToKey: "review", RequiredFields: []string{"pr_url"},
			Guards: []dworkflow.Guard{{Type: dworkflow.GuardFieldExists, Field: "pr_url"}}},
		{Key: "finish", FromKey: "doing", ToKey: "done"},
	}, "get_available_transitions", `{"task_id":"task-1"}`)
	list, _ := response["result"].(map[string]any)["structuredContent"].([]any)
	if len(list) != 2 {
		t.Fatalf("response = %v", response)
	}
	first, second := list[0].(map[string]any), list[1].(map[string]any)
	if !reflect.DeepEqual(first["required_fields"], []any{"pr_url"}) ||
		!reflect.DeepEqual(first["guards"], []any{map[string]any{"type": "field_exists", "field": "pr_url"}}) {
		t.Errorf("requirements are missing: %v", first)
	}
	if !reflect.DeepEqual(second["required_fields"], []any{}) || !reflect.DeepEqual(second["guards"], []any{}) {
		t.Errorf("no requirements must be empty lists: %v", second)
	}
}

func TestCompleteTask(t *testing.T) {
	drop := dworkflow.Transition{Key: "drop", FromKey: "doing", ToKey: "dropped"}
	finish := dworkflow.Transition{Key: "finish", FromKey: "doing", ToKey: "done", RequireResolution: true}
	store := newCard()
	wantFailure(t, callTool(t, store, []dworkflow.Transition{drop, finish}, "complete_task", `{"task_id":"task-1"}`),
		"validation_failed", `a resolution is required for transition "finish"`)
	response := callTool(t, store, []dworkflow.Transition{drop, finish}, "complete_task",
		`{"task_id":"task-1","resolution":"duplicate","duplicate_of_task_id":"task-2"}`)
	result, _ := response["result"].(map[string]any)
	card, _ := result["structuredContent"].(map[string]any)
	if card["state_key"] != "done" || card["resolution"] != "duplicate" || card["duplicate_of_task_id"] != "task-2" {
		t.Errorf("response = %v", response)
	}

	store = newCard()
	wantFailure(t, callTool(t, store, []dworkflow.Transition{drop}, "complete_task", `{"task_id":"task-1","note":"all done"}`),
		"invalid_transition", "no transition to a completed state")
	if store.task.StateKey != "doing" {
		t.Errorf("complete_task moved the card to %q", store.task.StateKey)
	}
}

func TestReleaseTaskRequiresTheVersion(t *testing.T) {
	for _, tool := range BuildTools(ToolDeps{}) {
		if tool.Name == "release_task" && !reflect.DeepEqual(tool.InputSchema["required"], []string{"task_id", "expected_version"}) {
			t.Errorf("required = %v", tool.InputSchema["required"])
		}
	}
	srv := NewServer(Deps{Tools: BuildTools(ToolDeps{})})
	wantFailure(t, rpcCall(t, srv, "release_task", `{"task_id":"task-1"}`), "validation_failed", `"expected_version"`)
}

func TestFailuresHideUnclassifiedErrors(t *testing.T) {
	failing := func(err error) *Server {
		return NewServer(Deps{Tools: []Tool{{Name: "x", Handler: func(context.Context, json.RawMessage) (any, error) { return nil, err }}}})
	}
	details := wantFailure(t, rpcCall(t, failing(errors.New("dial tcp 10.0.0.7: refused")), "x", `{}`), "internal_error", "internal server error")
	if details != nil {
		t.Errorf("details = %v", details)
	}
	conflict := apperrors.ConcurrencyConflict("task was modified concurrently").WithDetail("current_version", 7)
	details = wantFailure(t, rpcCall(t, failing(conflict), "x", `{}`), "concurrency_conflict", conflict.Error())
	if details["current_version"] != float64(7) {
		t.Errorf("details = %v", details)
	}
}

func (cardPorts) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}
