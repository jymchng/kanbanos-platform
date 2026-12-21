package main

import (
	"context"
	"encoding/json"
	"fmt"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appboard "github.com/kanbanos/platform/internal/application/board"
	appconfig "github.com/kanbanos/platform/internal/application/configuration"
	appentity "github.com/kanbanos/platform/internal/application/entity"
	apphierarchy "github.com/kanbanos/platform/internal/application/hierarchy"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	apptag "github.com/kanbanos/platform/internal/application/tag"
	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dconfig "github.com/kanbanos/platform/internal/domain/configuration"
	dentity "github.com/kanbanos/platform/internal/domain/entity"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dhierarchy "github.com/kanbanos/platform/internal/domain/hierarchy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// searchAdapters adapts individual services to the unified search source
// interface (application/search.Sources).
type searchAdapters struct {
	tasks    *apptask.Service
	entities *appentity.Service
	nodes    *apphierarchy.Service
	boards   *appboard.Service
}

func (a searchAdapters) Tasks(ctx context.Context, tenantID, workspaceID, query string, page pagination.PageRequest) (pagination.Page[dtask.Task], error) {
	return a.tasks.List(ctx, tenantID, dtask.Filter{WorkspaceID: workspaceID, Search: query}, page)
}

func (a searchAdapters) Entities(ctx context.Context, tenantID, workspaceID, query string, page pagination.PageRequest) (pagination.Page[dentity.Entity], error) {
	return a.entities.List(ctx, tenantID, appentity.Filter{WorkspaceID: workspaceID, Search: query}, page)
}

func (a searchAdapters) Nodes(ctx context.Context, tenantID, workspaceID, query string, page pagination.PageRequest) (pagination.Page[dhierarchy.Node], error) {
	return a.nodes.Search(ctx, tenantID, workspaceID, query, nil, page)
}

func (a searchAdapters) Boards(ctx context.Context, tenantID, workspaceID, query string, page pagination.PageRequest) (pagination.Page[dboard.BoardDefinition], error) {
	return a.boards.List(ctx, tenantID, workspaceID, page)
}

// actionExecutor bridges declarative automation actions to services
// (PRD 22.4). Loop protection and rate limiting live in the automation
// engine; permission checks live in the services.
type actionExecutor struct {
	tags          *apptag.Service
	notifications *appnotification.Service
}

func newActionExecutor(tasks *apptask.Service, tags *apptag.Service, notifications *appnotification.Service, agents *appagent.Service) appautomation.ActionExecutor {
	return &actionExecutor{tags: tags, notifications: notifications}
}

func (e *actionExecutor) Execute(ctx context.Context, def *dautomation.Definition, action dautomation.Action, evt devent.Event) error {
	switch action.Type {
	case dautomation.ActionAddTag:
		tagKey, _ := jsonStr(action.Config, "tag_key")
		if tagKey != "" {
			return e.tags.TagTarget(ctx, evt.TenantID, tagKey, "task", evt.AggregateID)
		}
		return nil
	case dautomation.ActionRemoveTag:
		tagKey, _ := jsonStr(action.Config, "tag_key")
		if tagKey != "" {
			return e.tags.UntagTarget(ctx, evt.TenantID, tagKey, "task", evt.AggregateID)
		}
		return nil
	case dautomation.ActionCreateComment:
		// Comment actions are executed by the worker through the task
		// service; wired in cmd/worker where the task service is present.
		return nil
	case dautomation.ActionSendNotification:
		title, _ := jsonStr(action.Config, "title")
		if title == "" {
			title = fmt.Sprintf("Automation: %s", def.Name)
		}
		return e.notifications.DispatchEvent(ctx, map[string]any{
			"automation": def.Key, "title": title,
			"assignee_ids": []any{evt.ActorID},
		}, evt.TenantID, "task.assigned", evt.AggregateType, evt.AggregateID)
	default:
		return nil
	}
}

func jsonStr(raw json.RawMessage, key string) (string, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", err
	}
	v, _ := m[key].(string)
	return v, nil
}

// mcpRecorder implements mcpserver.ToolRecorder over the MCP audit tables.
type mcpRecorder struct {
	store *postgres.Store
}

func newMCPRecorder(store *postgres.Store) *mcpRecorder { return &mcpRecorder{store: store} }

func (r *mcpRecorder) RecordToolInvocation(ctx context.Context, tenantID, identityID, sessionID, tool string, input json.RawMessage, status, errMsg string, durationMS int) error {
	_, err := r.store.Exec(ctx, `
		INSERT INTO mcp_tool_invocations (id, tenant_id, identity_id, session_id, tool, input, status, error, duration_ms, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,now())`,
		id.NewID(), tenantID, identityID, sessionID, tool, jsonOrEmpty(input), status, errMsg, durationMS)
	return err
}

func (r *mcpRecorder) RecordResourceAccess(ctx context.Context, tenantID, identityID, sessionID, uri string, status string) error {
	_, err := r.store.Exec(ctx, `
		INSERT INTO mcp_resource_access (id, tenant_id, identity_id, session_id, uri, status, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,now())`,
		id.NewID(), tenantID, identityID, sessionID, uri, status)
	return err
}

func jsonOrEmpty(v json.RawMessage) []byte {
	if len(v) == 0 {
		return []byte("{}")
	}
	return []byte(v)
}

// wireConfigurationEngine registers domain validators and publication
// materialization hooks into the configuration engine (PRD 8.2, 8.5).
func wireConfigurationEngine(configSvc *appconfig.Service, hierarchySvc *apphierarchy.Service, workflowSvc *appworkflow.Service, taskTypeSvc *apptask.TaskTypeService) {
	configSvc.RegisterValidator(dconfig.DomainHierarchySchema, apphierarchy.ValidateSchemaDocument)
	configSvc.RegisterValidator(dconfig.DomainWorkflow, appworkflow.ValidateDefinitionDocument)
	configSvc.RegisterValidator(dconfig.DomainTaskType, apptask.ValidateTaskTypeDocument)
	configSvc.RegisterValidator(dconfig.DomainEntityType, appentity.ValidateTypeDocument)

	configSvc.RegisterHook(dconfig.DomainHierarchySchema, func(ctx context.Context, def *dconfig.Definition, version int, document json.RawMessage) error {
		return hierarchySvc.SyncSchema(ctx, def.TenantID, def.ID, document)
	})
	configSvc.RegisterHook(dconfig.DomainWorkflow, func(ctx context.Context, def *dconfig.Definition, version int, document json.RawMessage) error {
		return workflowSvc.MaterializePublished(ctx, def.TenantID, def.ID, version, withKey(document, def.Key))
	})
	configSvc.RegisterHook(dconfig.DomainTaskType, func(ctx context.Context, def *dconfig.Definition, version int, document json.RawMessage) error {
		return taskTypeSvc.UpsertMaterialized(ctx, def.TenantID, def.Key, document)
	})
}

func withKey(document json.RawMessage, key string) json.RawMessage {
	var m map[string]any
	if err := json.Unmarshal(document, &m); err == nil {
		if _, exists := m["_key"]; !exists {
			m["_key"] = key
			if b, err := json.Marshal(m); err == nil {
				return b
			}
		}
	}
	return document
}
