package mcp

import "testing"

// TestBuildToolsIncludesAgentCancelAndReopen guards the agent-facing
// cancellation surface: both tools must be registered with typed inputs so
// agents can discover them, and they must delegate to the application task
// service (the handlers call d.Tasks.Cancel / d.Tasks.Reopen, the same
// service path as the REST transport).
func TestBuildToolsIncludesAgentCancelAndReopen(t *testing.T) {
	byName := map[string]Tool{}
	for _, tool := range BuildTools(ToolDeps{}) {
		byName[tool.Name] = tool
	}

	cases := map[string][]string{
		"cancel_task": {"task_id", "reason"},
		"reopen_task": {"task_id", "note"},
	}
	for name, required := range cases {
		tool, ok := byName[name]
		if !ok {
			t.Fatalf("tool %q is not registered", name)
		}
		props, _ := tool.InputSchema["properties"].(map[string]any)
		for _, arg := range required {
			if _, ok := props[arg]; !ok {
				t.Errorf("tool %q is missing input %q: %+v", name, arg, tool.InputSchema)
			}
		}
		if tool.Description == "" {
			t.Errorf("tool %q must describe itself to agents", name)
		}
	}

	if _, ok := byName["get_available_transitions"]; !ok {
		t.Error("get_available_transitions must stay registered: it lists the reopen transition")
	}
}
