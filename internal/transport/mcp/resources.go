package mcp

import (
	"context"
	"fmt"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// resourceTemplate describes parameterized resources.
type resourceTemplate struct {
	URITemplate string `json:"uriTemplate"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MimeType    string `json:"mimeType"`
}

var staticResources = []Resource{
	{URI: "platform://identity/me", Name: "My Identity", Description: "The authenticated caller's identity and memberships.", MimeType: "application/json"},
	{URI: "platform://workspaces", Name: "Workspaces", Description: "Accessible workspaces.", MimeType: "application/json"},
}

func resourceTemplates() []resourceTemplate {
	return []resourceTemplate{
		{URITemplate: "platform://hierarchy/{node_id}", Name: "Hierarchy Node", Description: "One hierarchy node with its type and metadata.", MimeType: "application/json"},
		{URITemplate: "platform://boards/{board_id}", Name: "Board", Description: "A board definition with columns and workflow.", MimeType: "application/json"},
		{URITemplate: "platform://tasks/{task_id}", Name: "Task", Description: "A task with state, assignees, and attributes.", MimeType: "application/json"},
		{URITemplate: "platform://tasks/{task_id}/activity", Name: "Task Activity", Description: "Comments and workflow history of a task.", MimeType: "application/json"},
		{URITemplate: "platform://workflows/{workflow_key}", Name: "Workflow", Description: "A published workflow definition.", MimeType: "application/json"},
	}
}

// resourceReader resolves resource URIs against the application services.
type resourceReader struct {
	deps ToolDeps
}

func readResource(ctx context.Context, deps Deps, idn appctx.IdentityContext, uri string) (any, error) {
	switch uri {
	case "platform://identity/me":
		id, err := deps.ToolsDeps.Identities.GetIdentity(ctx, idn.TenantID, idn.ID)
		if err != nil {
			return nil, err
		}
		memberships, err := deps.ToolsDeps.Identities.ListMemberships(ctx, idn.TenantID, idn.ID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"identity": id, "memberships": memberships}, nil
	case "platform://workspaces":
		return deps.ToolsDeps.Tenants.ListWorkspaces(ctx, idn.TenantID, pageParams(nil))
	}

	// Parameterized resources.
	var nodeID, boardID, taskID, wfKey string
	if matchURI(uri, "platform://hierarchy/", &nodeID) {
		return deps.ToolsDeps.Hierarchy.GetNode(ctx, idn.TenantID, nodeID)
	}
	if matchURI(uri, "platform://boards/", &boardID) {
		return deps.ToolsDeps.Boards.Get(ctx, idn.TenantID, boardID)
	}
	if matchURI(uri, "platform://tasks/", &taskID) {
		if after, ok := trimSuffixPrefix(uri, "platform://tasks/", "/activity"); ok {
			taskID = after
			comments, err := deps.ToolsDeps.Tasks.ListComments(ctx, idn.TenantID, taskID)
			if err != nil {
				return nil, err
			}
			history, err := deps.ToolsDeps.Workflows.ListHistory(ctx, idn.TenantID, taskID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"comments": comments, "workflow_history": history}, nil
		}
		return deps.ToolsDeps.Tasks.Get(ctx, idn.TenantID, taskID)
	}
	if matchURI(uri, "platform://workflows/", &wfKey) {
		return deps.ToolsDeps.Workflows.GetPublished(ctx, idn.TenantID, wfKey)
	}
	return nil, apperrors.NotFound("unknown resource %q", uri)
}

func matchURI(uri, prefix string, out *string) bool {
	if len(uri) > len(prefix) && uri[:len(prefix)] == prefix {
		*out = uri[len(prefix):]
		return true
	}
	return false
}

func trimSuffixPrefix(s, prefix, suffix string) (string, bool) {
	if len(s) > len(prefix)+len(suffix) && s[:len(prefix)] == prefix && s[len(s)-len(suffix):] == suffix {
		return s[len(prefix) : len(s)-len(suffix)], true
	}
	return "", false
}

// Prompt is a reusable, parameterized prompt template (PRD 19.9).
type Prompt struct {
	Name        string
	Description string
	Arguments   []promptArgument
	Render      func(args map[string]string) []map[string]any
}

type promptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

func textMessage(role, text string) map[string]any {
	return map[string]any{
		"role": role,
		"content": map[string]any{
			"type": "text",
			"text": text,
		},
	}
}

// BuildPrompts returns the initial prompt catalogue (PRD 19.9).
func BuildPrompts() []Prompt {
	return []Prompt{
		{
			Name:        "discover_work",
			Description: "Guide an agent through discovering work that matches its capabilities and authorization scope.",
			Arguments:   []promptArgument{{Name: "workspace_id", Description: "Workspace to search; omit for all accessible workspaces", Required: false}},
			Render: func(args map[string]string) []map[string]any {
				ws := args["workspace_id"]
				wsPart := ""
				if ws != "" {
					wsPart = fmt.Sprintf(" in workspace %s", ws)
				}
				return []map[string]any{
					textMessage("user", "Discover work I can do"+wsPart+".\n\n"+
						"Steps:\n"+
						"1. Call get_my_identity and get_my_memberships to confirm your access scope.\n"+
						"2. Call list_available_tasks to find unclaimed tasks"+wsPart+".\n"+
						"3. For each candidate, call get_task and compare its task type's required capabilities (list_task_types) against your capabilities.\n"+
						"4. Prefer tasks whose workflow state is ready or awaiting execution.\n"+
						"5. Present the top candidates with title, state, and why they match. Do not claim anything yet."),
				}
			},
		},
		{
			Name:        "execute_task",
			Description: "Guide an agent through inspecting, claiming, executing, updating, and completing a task.",
			Arguments:   []promptArgument{{Name: "task_id", Description: "The task to execute", Required: true}},
			Render: func(args map[string]string) []map[string]any {
				return []map[string]any{
					textMessage("user", fmt.Sprintf("Execute task %s end to end.\n\n"+
						"Steps:\n"+
						"1. get_task: read title, description, attributes, state, and version.\n"+
						"2. get_available_transitions: confirm the next allowed transition.\n"+
						"3. claim_task with the current version (concurrency-safe claim).\n"+
						"4. add_execution_progress as you work so humans can follow along.\n"+
						"5. Record results in attributes (e.g. pr_url): pass the transition's required_fields and the fields of its field_exists and field_not_empty guards as attributes to transition_task, which merges them. update_task replaces all attributes, so include the ones to keep.\n"+
						"6. complete_task (or transition_task for intermediate states).\n"+
						"7. complete_agent_execution with output references.\n"+
						"If a guard blocks a transition, fix the underlying issue (e.g. add the missing attribute) rather than bypassing the workflow.", args["task_id"])),
				}
			},
		},
		{
			Name:        "project_overview",
			Description: "Produce a contextual summary of an accessible project (hierarchy node).",
			Arguments:   []promptArgument{{Name: "node_id", Description: "Hierarchy node id", Required: true}},
			Render: func(args map[string]string) []map[string]any {
				return []map[string]any{
					textMessage("user", fmt.Sprintf("Summarize project %s.\n\n"+
						"1. get_hierarchy_node for the node itself; get_hierarchy_ancestors for its position in the organization.\n"+
						"2. get_hierarchy_descendants for its structure.\n"+
						"3. search_hierarchy and search_everything for related boards and tasks.\n"+
						"4. Summarize: structure, active work by state, notable risks (blocked tasks, approaching due dates), and owning teams.", args["node_id"])),
				}
			},
		},
		{
			Name:        "delegate_task",
			Description: "Help an authorized coordinator agent identify appropriate agents and delegate work.",
			Arguments: []promptArgument{
				{Name: "task_id", Description: "Task to delegate", Required: true},
				{Name: "instructions", Description: "Instructions for the delegate", Required: false},
			},
			Render: func(args map[string]string) []map[string]any {
				return []map[string]any{
					textMessage("user", fmt.Sprintf("Delegate task %s to a suitable agent.\n\n"+
						"1. get_task to understand the required capabilities (task type).\n"+
						"2. list_agents and compare capabilities; pick an available agent within concurrency limits.\n"+
						"3. delegate_task with clear instructions.\n"+
						"4. Report the delegation record to the user.", args["task_id"])),
				}
			},
		},
		{
			Name:        "review_task",
			Description: "Guide an agent through reviewing a completed task against its acceptance criteria.",
			Arguments:   []promptArgument{{Name: "task_id", Description: "Task to review", Required: true}},
			Render: func(args map[string]string) []map[string]any {
				return []map[string]any{
					textMessage("user", fmt.Sprintf("Review task %s.\n\n"+
						"1. get_task: read acceptance criteria attributes and current state.\n"+
						"2. list_task_comments and list_task_relationships for context (links, PRs, tests).\n"+
						"3. Check each acceptance criterion explicitly.\n"+
						"4. If the work satisfies the criteria, transition_task to the next state; otherwise add_task_comment listing what is missing.", args["task_id"])),
				}
			},
		},
		{
			Name:        "investigate_blocked_work",
			Description: "Help an agent inspect blocked tasks, dependencies, and possible resolutions.",
			Arguments:   []promptArgument{{Name: "workspace_id", Description: "Workspace scope", Required: true}},
			Render: func(args map[string]string) []map[string]any {
				return []map[string]any{
					textMessage("user", fmt.Sprintf("Investigate blocked work in workspace %s.\n\n"+
						"1. search_tasks for tasks in blocked states.\n"+
						"2. For each, list_task_relationships to find depends_on/blocks edges.\n"+
						"3. Identify upstream tasks still open and the owning assignees.\n"+
						"4. Propose concrete unblock actions (finish dependency, escalate to assignee, re-scope).", args["workspace_id"])),
				}
			},
		},
	}
}

// transitionsToMaps projects workflow transitions into the JSON shape MCP
// tools return.
func transitionsToMaps(transitions []apptask.AvailableTransition) []map[string]any {
	out := []map[string]any{}
	for _, t := range transitions {
		m := map[string]any{
			"key": t.Key, "label": t.Label, "from": t.FromKey, "to": t.ToKey,
			"to_terminal": t.ToTerminal, "require_resolution": t.RequireResolution,
			"require_duplicate_of": t.RequireDuplicateOf,
			"required_fields":      append([]string{}, t.RequiredFields...),
			"guards":               append([]dworkflow.Guard{}, t.Guards...),
			"allowed":              t.Allowed,
		}
		if !t.Allowed {
			m["denied_reason"] = t.DeniedReason
		}
		out = append(out, m)
	}
	return out
}

// StaticResources returns the non-parameterized resource list.
func StaticResources() []Resource {
	return staticResources
}
