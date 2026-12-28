package mcp

import (
	"context"
	"encoding/json"
	"time"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	appboard "github.com/kanbanos/platform/internal/application/board"
	apphierarchy "github.com/kanbanos/platform/internal/application/hierarchy"
	appidentity "github.com/kanbanos/platform/internal/application/identity"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	appsearch "github.com/kanbanos/platform/internal/application/search"
	apptask "github.com/kanbanos/platform/internal/application/task"
	apptenant "github.com/kanbanos/platform/internal/application/tenant"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// ToolDeps is the concrete service surface tools delegate to. Tools are
// transport adapters: all validation and authorization lives in the
// application services (anti-pattern 34.11).
type ToolDeps struct {
	Tenants       *apptenant.Service
	Identities    *appidentity.Service
	Hierarchy     *apphierarchy.Service
	Boards        *appboard.Service
	Workflows     *appworkflow.Service
	Tasks         *apptask.Service
	TaskTypes     *apptask.TaskTypeService
	Agents        *appagent.Service
	Search        *appsearch.Service
	Messages      *appagentmsg.Service
	Notifications *appnotification.Service
	AgentEvents   *appagentevents.Service
}

// args helpers.

func argString(args map[string]any, key string) (string, error) {
	v, ok := args[key].(string)
	if !ok || v == "" {
		return "", apperrors.Validation("missing required argument %q", key)
	}
	return v, nil
}

func argStringOr(args map[string]any, key, def string) string {
	if v, ok := args[key].(string); ok && v != "" {
		return v
	}
	return def
}

func argIntOr(args map[string]any, key string, def int) int {
	if v, ok := args[key].(float64); ok {
		return int(v)
	}
	return def
}

func argBoolOr(args map[string]any, key string, def bool) bool {
	if v, ok := args[key].(bool); ok {
		return v
	}
	return def
}

func argStringSlice(args map[string]any, key string) []string {
	arr, ok := args[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func pageParams(args map[string]any) pagination.PageRequest {
	return pagination.PageRequest{Limit: argIntOr(args, "limit", 50), Offset: argIntOr(args, "offset", 0)}
}

func mustJSONRaw(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

func caller(ctx context.Context) (appctx.IdentityContext, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return appctx.IdentityContext{}, apperrors.Unauthorized("authentication required")
	}
	return idn, nil
}

// schema helpers produce concise JSON Schemas (PRD 19.6 typed inputs).

func schema(props map[string]any, required ...string) map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": props,
		"required":   required,
		// Unknown arguments are rejected; see Tool.checkArgs.
		"additionalProperties": false,
	}
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func numProp(desc string) map[string]any {
	return map[string]any{"type": "number", "description": desc}
}

func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func strSliceProp(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

// BuildTools constructs the full tool catalogue organized by capability
// (PRD 19.5). Every tool requires an authenticated session; authorization
// is enforced inside the application services they delegate to. Tool
// descriptions are written for AI agents: what it does, when to use it,
// inputs, constraints, and expected results (PRD 19.6).
func BuildTools(d ToolDeps) []Tool {
	tools := []Tool{}

	// A. Identity and discovery tools.
	tools = append(tools,
		Tool{
			Name:        "get_my_identity",
			Description: "Return the authenticated caller's identity: id, type (human/agent), username, display name. Use this first to understand who you are in the platform.",
			InputSchema: schema(map[string]any{}),
			Handler: func(ctx context.Context, _ json.RawMessage) (any, error) {
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				id, err := d.Identities.GetIdentity(ctx, idn.TenantID, idn.ID)
				if err != nil {
					return nil, err
				}
				return map[string]any{
					"id": id.ID, "type": id.Type, "username": id.Username,
					"display_name": id.DisplayName, "tenant_id": idn.TenantID,
				}, nil
			},
		},
		Tool{
			Name:        "get_my_memberships",
			Description: "List the caller's memberships: which resources (tenant, workspace, hierarchy node, board) they belong to and with which roles. Use this to understand your access scope.",
			InputSchema: schema(map[string]any{}),
			Handler: func(ctx context.Context, _ json.RawMessage) (any, error) {
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Identities.ListMemberships(ctx, idn.TenantID, idn.ID)
			},
		},
		Tool{
			Name:        "list_accessible_workspaces",
			Description: "List workspaces visible to the caller. Each workspace may use a different hierarchy schema and terminology.",
			InputSchema: schema(map[string]any{
				"limit":  numProp("max results (default 50)"),
				"offset": numProp("pagination offset"),
			}),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tenants.ListWorkspaces(ctx, idn.TenantID, pageParams(a))
			},
		},
	)

	// C. Hierarchy tools.
	tools = append(tools,
		Tool{
			Name:        "list_hierarchy_children",
			Description: "List the children of a hierarchy node. The hierarchy is fully configuration-driven: node types vary per tenant (e.g. Organization>Department>Team or Program>Laboratory>Experiment).",
			InputSchema: schema(map[string]any{"node_id": strProp("parent node id")}, "node_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				nodeID, err := argString(a, "node_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Hierarchy.ListChildren(ctx, idn.TenantID, nodeID, false)
			},
		},
		Tool{
			Name:        "get_hierarchy_ancestors",
			Description: "Return the ancestor chain of a hierarchy node, ordered root to parent.",
			InputSchema: schema(map[string]any{"node_id": strProp("node id")}, "node_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				nodeID, err := argString(a, "node_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Hierarchy.Ancestors(ctx, idn.TenantID, nodeID)
			},
		},
		Tool{
			Name:        "get_hierarchy_descendants",
			Description: "Return all descendants of a hierarchy node (subtree, excluding the node itself).",
			InputSchema: schema(map[string]any{"node_id": strProp("node id")}, "node_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				nodeID, err := argString(a, "node_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Hierarchy.Descendants(ctx, idn.TenantID, nodeID, 500)
			},
		},
		Tool{
			Name:        "get_hierarchy_node",
			Description: "Get one hierarchy node by id: name, type, parent, depth, metadata.",
			InputSchema: schema(map[string]any{"node_id": strProp("node id")}, "node_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				nodeID, err := argString(a, "node_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Hierarchy.GetNode(ctx, idn.TenantID, nodeID)
			},
		},
		Tool{
			Name:        "search_hierarchy",
			Description: "Search hierarchy nodes by name within a workspace.",
			InputSchema: schema(map[string]any{
				"workspace_id": strProp("workspace id"),
				"q":            strProp("name query"),
			}, "q"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				q, err := argString(a, "q")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Hierarchy.Search(ctx, idn.TenantID, argStringOr(a, "workspace_id", ""), q, nil, pageParams(a))
			},
		},
	)

	// E. Board tools.
	tools = append(tools,
		Tool{
			Name:        "list_boards",
			Description: "List boards in a workspace. A board is a visualization/operational context; columns are projections of workflow states.",
			InputSchema: schema(map[string]any{"workspace_id": strProp("workspace id")}, "workspace_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				workspaceID, err := argString(a, "workspace_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Boards.List(ctx, idn.TenantID, workspaceID, "", pageParams(a))
			},
		},
		Tool{
			Name:        "get_board",
			Description: "Get a board definition: workflow, task types, columns, swimlanes, WIP configuration.",
			InputSchema: schema(map[string]any{"board_id": strProp("board id")}, "board_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				boardID, err := argString(a, "board_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Boards.Get(ctx, idn.TenantID, boardID)
			},
		},
	)

	// F. Workflow tools.
	tools = append(tools,
		Tool{
			Name:        "list_workflows",
			Description: "List published workflow definitions. Workflows are configuration: states and transitions vary per tenant and per board.",
			InputSchema: schema(map[string]any{}),
			Handler: func(ctx context.Context, _ json.RawMessage) (any, error) {
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Workflows.ListPublished(ctx, idn.TenantID)
			},
		},
		Tool{
			Name:        "get_available_transitions",
			Description: "List the workflow transitions out of a task's current state. allowed=false means you may not execute it; denied_reason says why. required_fields and guards say what the card must satisfy; they are checked when you execute it. Call this before transition_task.",
			InputSchema: schema(map[string]any{"task_id": strProp("task id")}, "task_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				transitions, err := d.Tasks.TransitionsFor(ctx, idn.TenantID, taskID)
				if err != nil {
					return nil, err
				}
				return transitionsToMaps(transitions), nil
			},
		},
		Tool{
			Name:        "transition_task",
			Description: "Move a task through a workflow transition (e.g. start implementation, submit for review). Send missing required_fields, and the fields of field_exists and field_not_empty guards, in attributes. On failure, error data has the code and details (e.g. missing_fields).",
			InputSchema: schema(map[string]any{
				"task_id":              strProp("task id"),
				"transition_key":       strProp("transition key from get_available_transitions"),
				"note":                 strProp("optional transition note"),
				"resolution":           strProp("terminal resolution: completed, duplicate, wont_do or cancelled"),
				"duplicate_of_task_id": strProp("original task id when the resolution is duplicate"),
				"attributes":           map[string]any{"type": "object", "description": "custom attributes to set with the move, merged into the existing ones; fields other than the transition's required_fields and the fields of its field_exists and field_not_empty guards need edit permission"},
				"actions": map[string]any{"type": "array", "description": "optional ordered post-transition actions (assign, set_fields, add_tags, remove_tags, comment, notify, create_link); each needs the permission of doing it directly",
					"items": map[string]any{"type": "object", "additionalProperties": true}},
			}, "task_id", "transition_key"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				key, err := argString(a, "transition_key")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				var actions []dworkflow.PostTransitionAction
				if raw, ok := a["actions"]; ok {
					encoded, _ := json.Marshal(raw)
					if err := json.Unmarshal(encoded, &actions); err != nil {
						return nil, apperrors.Validation("actions: %v", err)
					}
				}
				var attributes map[string]any
				if raw, ok := a["attributes"]; ok && raw != nil {
					if attributes, ok = raw.(map[string]any); !ok {
						return nil, apperrors.Validation("attributes must be an object")
					}
				}
				return d.Tasks.Transition(ctx, idn.TenantID, taskID, apptask.TransitionInput{
					TransitionKey:     key,
					Note:              argStringOr(a, "note", ""),
					Resolution:        argStringOr(a, "resolution", ""),
					DuplicateOfTaskID: argStringOr(a, "duplicate_of_task_id", ""),
					Attributes:        attributes,
					Actions:           actions,
				})
			},
		},
	)

	// G. Task tools.
	tools = append(tools,
		Tool{
			Name:        "list_my_tasks",
			Description: "List tasks assigned to the caller within a workspace.",
			InputSchema: schema(map[string]any{"workspace_id": strProp("workspace id")}, "workspace_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				workspaceID, err := argString(a, "workspace_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.List(ctx, idn.TenantID, dtask.Filter{
					WorkspaceID: workspaceID, AssigneeIDs: []string{idn.ID},
				}, pageParams(a))
			},
		},
		Tool{
			Name:        "list_available_tasks",
			Description: "List unclaimed (unassigned) tasks in a workspace, optionally filtered by state. Use for work discovery.",
			InputSchema: schema(map[string]any{
				"workspace_id": strProp("workspace id"),
				"state":        strProp("optional state key filter"),
			}, "workspace_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				workspaceID, err := argString(a, "workspace_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				f := dtask.Filter{WorkspaceID: workspaceID, Unassigned: true}
				if st := argStringOr(a, "state", ""); st != "" {
					f.StateKeys = []string{st}
				}
				return d.Tasks.List(ctx, idn.TenantID, f, pageParams(a))
			},
		},
		Tool{
			Name:        "search_tasks",
			Description: "Search tasks by title within a workspace.",
			InputSchema: schema(map[string]any{
				"workspace_id": strProp("workspace id"),
				"q":            strProp("title query"),
			}, "workspace_id", "q"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				workspaceID, err := argString(a, "workspace_id")
				if err != nil {
					return nil, err
				}
				q, err := argString(a, "q")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.List(ctx, idn.TenantID, dtask.Filter{WorkspaceID: workspaceID, Search: q}, pageParams(a))
			},
		},
		Tool{
			Name:        "get_task",
			Description: "Get a task by id: title, description, workflow state, assignees, attributes, due date, and current version.",
			InputSchema: schema(map[string]any{"task_id": strProp("task id")}, "task_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.Get(ctx, idn.TenantID, taskID)
			},
		},
		Tool{
			Name:        "create_task",
			Description: "Create a task of a configured task type. Workflow and initial state come from the type configuration. Attributes must match the type's schema.",
			InputSchema: schema(map[string]any{
				"workspace_id": strProp("workspace id"),
				"type_key":     strProp("task type key (from list_task_types)"),
				"title":        strProp("task title (1-300 chars)"),
				"description":  strProp("task description"),
				"priority":     strProp("critical|high|medium|low"),
				"assignee_ids": strSliceProp("identity ids to assign"),
				"node_id":      strProp("hierarchy node the task belongs to"),
				"board_id":     strProp("board the task appears on"),
				"attributes":   map[string]any{"type": "object", "description": "custom attributes per the task type schema"},
				"due_date":     strProp("RFC3339 due date"),
			}, "workspace_id", "type_key", "title"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				workspaceID, err := argString(a, "workspace_id")
				if err != nil {
					return nil, err
				}
				typeKey, err := argString(a, "type_key")
				if err != nil {
					return nil, err
				}
				title, err := argString(a, "title")
				if err != nil {
					return nil, err
				}
				in := apptask.CreateInput{
					WorkspaceID: workspaceID,
					TypeKey:     typeKey,
					Title:       title,
					Description: argStringOr(a, "description", ""),
					Priority:    dtask.Priority(argStringOr(a, "priority", "")),
					AssigneeIDs: argStringSlice(a, "assignee_ids"),
				}
				if attrs, ok := a["attributes"].(map[string]any); ok {
					in.Attributes = mustJSONRaw(attrs)
				}
				if v, ok := a["node_id"].(string); ok && v != "" {
					in.NodeID = &v
				}
				if v, ok := a["board_id"].(string); ok && v != "" {
					in.BoardID = &v
				}
				if v, ok := a["due_date"].(string); ok && v != "" {
					t, err := time.Parse(time.RFC3339, v)
					if err != nil {
						return nil, apperrors.Validation("due_date must be RFC3339")
					}
					in.DueDate = &t
				}
				return d.Tasks.Create(ctx, in)
			},
		},
		Tool{
			Name:        "update_task",
			Description: "Update task fields with optimistic concurrency: pass the version you read (from get_task). Conflicts return concurrency_conflict; reload and retry.",
			InputSchema: schema(map[string]any{
				"task_id":          strProp("task id"),
				"expected_version": numProp("version from get_task"),
				"title":            strProp("new title"),
				"description":      strProp("new description"),
				"priority":         strProp("critical|high|medium|low"),
				"assignee_ids":     strSliceProp("replace assignees"),
				"attributes":       map[string]any{"type": "object", "description": "replaces all custom attributes: include the ones to keep"},
			}, "task_id", "expected_version"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				in := dtask.UpdateInput{ExpectedVersion: argIntOr(a, "expected_version", 0)}
				if v, ok := a["title"].(string); ok {
					in.Title = &v
				}
				if v, ok := a["description"].(string); ok {
					in.Description = &v
				}
				if v, ok := a["priority"].(string); ok {
					p := dtask.Priority(v)
					in.Priority = &p
				}
				if ids := argStringSlice(a, "assignee_ids"); ids != nil {
					in.AssigneeIDs = &ids
				}
				if attrs, ok := a["attributes"].(map[string]any); ok {
					in.Attributes = mustJSONRaw(attrs)
				}
				return d.Tasks.Update(ctx, idn.TenantID, taskID, in)
			},
		},
		Tool{
			Name:        "claim_task",
			Description: "Atomically claim an unassigned task for the authenticated agent and start an execution record. Fails with concurrency_conflict when another actor claimed it first. A task you already work on is returned with its running execution. Checks capability and concurrency limits.",
			InputSchema: schema(map[string]any{
				"task_id":          strProp("task id"),
				"expected_version": numProp("version from get_task"),
			}, "task_id", "expected_version"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Agents.ClaimTask(ctx, idn.TenantID, taskID, idn.ID, argIntOr(a, "expected_version", 0))
			},
		},
		Tool{
			Name:        "release_task",
			Description: "Release a claimed task back to the pool (e.g. when unable to complete it) and cancel its open execution. Fails with conflict when you do not hold the task.",
			InputSchema: schema(map[string]any{
				"task_id":          strProp("task id"),
				"expected_version": numProp("version from get_task"),
			}, "task_id", "expected_version"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				if _, ok := a["expected_version"].(float64); !ok {
					return nil, apperrors.Validation("missing required argument %q", "expected_version")
				}
				return d.Agents.ReleaseTask(ctx, idn.TenantID, taskID, idn.ID, argIntOr(a, "expected_version", 0))
			},
		},
		Tool{
			Name:        "complete_task",
			Description: "Move a task to its completed workflow state, with the same checks as transition_task. Never cancels: returns invalid_transition when no completed state can be reached from the current one.",
			InputSchema: schema(map[string]any{
				"task_id":              strProp("task id"),
				"note":                 strProp("completion note"),
				"resolution":           strProp("completed, duplicate, wont_do or cancelled; needed when the transition has require_resolution"),
				"duplicate_of_task_id": strProp("original task id when the resolution is duplicate"),
			}, "task_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.CompleteTask(ctx, idn.TenantID, taskID, apptask.CompleteInput{
					Note:              argStringOr(a, "note", ""),
					Resolution:        argStringOr(a, "resolution", ""),
					DuplicateOfTaskID: argStringOr(a, "duplicate_of_task_id", ""),
				})
			},
		},
		Tool{
			Name:        "cancel_task",
			Description: "Cancel a task with a mandatory reason. The card leaves active work (cancelled workflow state, or archived when the workflow has none), the reason/actor/timestamp are stored, a system comment and task.cancelled event are written, and the reporter/assignees are notified. Reversible with reopen_task.",
			InputSchema: schema(map[string]any{
				"task_id": strProp("task id"),
				"reason":  strProp("why the task is cancelled (3-2000 chars)"),
			}, "task_id", "reason"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				reason, err := argString(a, "reason")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.Cancel(ctx, idn.TenantID, taskID, apptask.CancelInput{Reason: reason})
			},
		},
		Tool{
			Name:        "reopen_task",
			Description: "Reopen a cancelled task and return it to active work. A note is mandatory; the original cancellation reason/actor stay in workflow history, a system comment and the task.reopened event. Use get_available_transitions to see the target state first.",
			InputSchema: schema(map[string]any{
				"task_id": strProp("task id"),
				"note":    strProp("why the task is reopened (3-2000 chars)"),
			}, "task_id", "note"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				note, err := argString(a, "note")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.Reopen(ctx, idn.TenantID, taskID, apptask.ReopenInput{Note: note})
			},
		},
		Tool{
			Name:        "add_task_comment",
			Description: "Add a comment to a task. Comments appear in the activity timeline; mention identities to notify them.",
			InputSchema: schema(map[string]any{
				"task_id":           strProp("task id"),
				"body":              strProp("comment text (1-10000 chars)"),
				"internal":          boolProp("internal note"),
				"parent_comment_id": strProp("optional comment id to reply to"),
			}, "task_id", "body"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				body, err := argString(a, "body")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.AddComment(ctx, idn.TenantID, taskID, apptask.CommentInput{
					Body:            body,
					Internal:        argBoolOr(a, "internal", false),
					ParentCommentID: argStringOr(a, "parent_comment_id", ""),
				})
			},
		},
		Tool{
			Name:        "resolve_task_comment",
			Description: "Resolve or unresolve a task comment thread entry, recording who and when.",
			InputSchema: schema(map[string]any{
				"task_id":    strProp("task id"),
				"comment_id": strProp("comment id"),
				"resolved":   boolProp("true to resolve (default), false to reopen"),
				"note":       strProp("optional resolution note"),
			}, "task_id", "comment_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				commentID, err := argString(a, "comment_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				if argBoolOr(a, "resolved", true) {
					return d.Tasks.ResolveComment(ctx, idn.TenantID, taskID, commentID, argStringOr(a, "note", ""))
				}
				return d.Tasks.UnresolveComment(ctx, idn.TenantID, taskID, commentID)
			},
		},
		Tool{
			Name:        "list_task_comments",
			Description: "List comments on a task in chronological order.",
			InputSchema: schema(map[string]any{"task_id": strProp("task id")}, "task_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.ListComments(ctx, idn.TenantID, taskID)
			},
		},
		Tool{
			Name:        "create_task_relationship",
			Description: "Link two tasks with a typed relationship: parent_child, blocks, depends_on, related_to, duplicates, clones, caused_by, implements, tests, references. The response and list tools expose both ends, so clients can show the forward or inverse label.",
			InputSchema: schema(map[string]any{
				"from_task_id": strProp("source task id"),
				"to_task_id":   strProp("target task id"),
				"type_key":     strProp("relationship type"),
			}, "from_task_id", "to_task_id", "type_key"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				from, err := argString(a, "from_task_id")
				if err != nil {
					return nil, err
				}
				to, err := argString(a, "to_task_id")
				if err != nil {
					return nil, err
				}
				typ, err := argString(a, "type_key")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.CreateRelationship(ctx, idn.TenantID, apptask.CreateRelationshipInput{
					FromTaskID: from, ToTaskID: to, TypeKey: typ,
				})
			},
		},
		Tool{
			Name:        "list_task_relationships",
			Description: "List typed relationships of a task (both directions).",
			InputSchema: schema(map[string]any{"task_id": strProp("task id")}, "task_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Tasks.ListRelationships(ctx, idn.TenantID, taskID)
			},
		},
	)

	// I. Agent tools.
	tools = append(tools,
		Tool{
			Name:        "list_agents",
			Description: "List registered agents with their capabilities and concurrency limits. Use to find a suitable delegate.",
			InputSchema: schema(map[string]any{}),
			Handler: func(ctx context.Context, _ json.RawMessage) (any, error) {
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Agents.ListProfiles(ctx, idn.TenantID, nil, pagination.PageRequest{Limit: 100})
			},
		},
		Tool{
			Name:        "get_agent",
			Description: "Get one agent profile: provider, model, capabilities, limits, status.",
			InputSchema: schema(map[string]any{"agent_id": strProp("agent id")}, "agent_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				agentID, err := argString(a, "agent_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Agents.GetProfile(ctx, idn.TenantID, agentID)
			},
		},
		Tool{
			Name:        "delegate_task",
			Description: "Delegate a task to another agent with matching capabilities (coordinator flow). Creates an auditable delegation record.",
			InputSchema: schema(map[string]any{
				"task_id":           strProp("task id"),
				"delegate_agent_id": strProp("target agent id"),
				"note":              strProp("delegation instructions"),
			}, "task_id", "delegate_agent_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				taskID, err := argString(a, "task_id")
				if err != nil {
					return nil, err
				}
				delegate, err := argString(a, "delegate_agent_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Agents.Delegate(ctx, idn.TenantID, appagent.DelegationInput{
					TaskID: taskID, CoordinatorID: idn.ID, DelegateAgentID: delegate, Note: argStringOr(a, "note", ""),
				})
			},
		},
		Tool{
			Name:        "complete_agent_execution",
			Description: "Close an execution record as completed with output references. Use the execution id returned by claim_task. Fails with conflict when it is already finished.",
			InputSchema: schema(map[string]any{
				"execution_id": strProp("execution id from claim_task"),
				"output_refs":  strSliceProp("artifact references"),
			}, "execution_id"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				execID, err := argString(a, "execution_id")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Agents.CompleteExecution(ctx, idn.TenantID, appagent.CompleteExecutionInput{
					ExecutionID: execID, OutputRefs: argStringSlice(a, "output_refs"),
				})
			},
		},
		Tool{
			Name:        "fail_agent_execution",
			Description: "Close an execution record as failed with an error description. Fails with conflict when it is already finished.",
			InputSchema: schema(map[string]any{
				"execution_id": strProp("execution id from claim_task"),
				"error":        strProp("what went wrong"),
			}, "execution_id", "error"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				execID, err := argString(a, "execution_id")
				if err != nil {
					return nil, err
				}
				msg, err := argString(a, "error")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Agents.FailExecution(ctx, idn.TenantID, appagent.FailExecutionInput{ExecutionID: execID, Error: msg})
			},
		},
		Tool{
			Name:        "add_execution_progress",
			Description: "Append a progress log line to a running execution (observable by humans watching the board).",
			InputSchema: schema(map[string]any{
				"execution_id": strProp("execution id"),
				"log":          strProp("progress note"),
			}, "execution_id", "log"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				execID, err := argString(a, "execution_id")
				if err != nil {
					return nil, err
				}
				log, err := argString(a, "log")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Agents.AddProgress(ctx, idn.TenantID, appagent.ProgressInput{ExecutionID: execID, Log: log})
			},
		},
	)

	// K. Search and catalogue.
	tools = append(tools,
		Tool{
			Name:        "search_everything",
			Description: "Unified authorized search across tasks, hierarchy nodes, boards, and entities. Results respect the caller's scope.",
			InputSchema: schema(map[string]any{
				"q":            strProp("search query"),
				"workspace_id": strProp("optional workspace scope"),
			}, "q"),
			Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a map[string]any
				_ = json.Unmarshal(args, &a)
				q, err := argString(a, "q")
				if err != nil {
					return nil, err
				}
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.Search.Everything(ctx, idn.TenantID, argStringOr(a, "workspace_id", ""), q, 10)
			},
		},
		Tool{
			Name:        "list_task_types",
			Description: "List configured task types with their workflows and required agent capabilities.",
			InputSchema: schema(map[string]any{}),
			Handler: func(ctx context.Context, _ json.RawMessage) (any, error) {
				idn, err := caller(ctx)
				if err != nil {
					return nil, err
				}
				return d.TaskTypes.List(ctx, idn.TenantID, nil, pagination.PageRequest{Limit: 100})
			},
		},
	)

	tools = append(tools, messageTools(d)...)
	return append(tools, collabTools(d)...)
}
