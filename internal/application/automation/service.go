// Package automation implements the declarative automation engine (PRD 22):
// trigger matching, condition evaluation, action execution, rate limiting,
// and loop protection. No arbitrary code is ever evaluated (anti-pattern 34.8).
package automation

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// Repository abstracts automation persistence.
type Repository interface {
	CreateDefinition(ctx context.Context, a *dautomation.Definition) error
	GetDefinition(ctx context.Context, tenantID, automationID string) (*dautomation.Definition, error)
	GetDefinitionByKey(ctx context.Context, tenantID, key string) (*dautomation.Definition, error)
	ListDefinitions(ctx context.Context, tenantID string, page pagination.PageRequest) ([]dautomation.Definition, int64, error)
	UpdateDefinition(ctx context.Context, a *dautomation.Definition) error
	DeleteDefinition(ctx context.Context, tenantID, automationID string) error
	ListEnabled(ctx context.Context, tenantID string) ([]dautomation.Definition, error)

	CreateRun(ctx context.Context, r *dautomation.Run) error
	FinishRun(ctx context.Context, r *dautomation.Run) error
	CountRunsSince(ctx context.Context, automationID string, since time.Time) (int, error)
	ListRuns(ctx context.Context, tenantID, automationID string, page pagination.PageRequest) ([]dautomation.Run, int64, error)
}

// ActionExecutor executes one declarative action. Implemented in the
// composition root, bridging to the task/tag/notification/agent engines.
type ActionExecutor interface {
	Execute(ctx context.Context, def *dautomation.Definition, action dautomation.Action, evt devent.Event) error
}

// Service implements automation use cases.
type Service struct {
	repo     Repository
	enforcer apppolicy.Enforcer
	executor ActionExecutor
}

func NewService(repo Repository, enforcer apppolicy.Enforcer, executor ActionExecutor) *Service {
	return &Service{repo: repo, enforcer: enforcer, executor: executor}
}

// requireConfigure authorizes automation administration. Actions run as the
// platform, so whoever defines them acts with more than their own rights.
func (s *Service) requireConfigure(ctx context.Context, tenantID string) error {
	return apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionConfigure, "automation", tenantID)
}

// CreateInput is the validated input for automation creation.
type CreateInput struct {
	WorkspaceID *string                      `json:"workspace_id"`
	Key         string                       `json:"key"`
	Name        string                       `json:"name"`
	Description string                       `json:"description"`
	Enabled     bool                         `json:"enabled"`
	Trigger     dautomation.TriggerSpec      `json:"trigger"`
	Conditions  []dautomation.Condition      `json:"conditions"`
	Actions     []dautomation.Action         `json:"actions"`
	Policy      *dautomation.ExecutionPolicy `json:"execution_policy"`
}

// Create validates and persists an automation definition (PRD 22.1).
func (s *Service) Create(ctx context.Context, in CreateInput) (*dautomation.Definition, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := s.requireConfigure(ctx, idn.TenantID); err != nil {
		return nil, err
	}
	if err := validate.StableKey("key", in.Key); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	if !in.Trigger.Type.Valid() {
		return nil, apperrors.Validation("unsupported trigger type %q", string(in.Trigger.Type))
	}
	if len(in.Actions) == 0 {
		return nil, apperrors.Validation("at least one action is required")
	}
	for i, a := range in.Actions {
		if !a.Type.Valid() {
			return nil, apperrors.Validation("actions[%d] has unsupported action type %q", i, string(a.Type))
		}
	}
	if err := validateConditions(in.Conditions, 0); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	a := &dautomation.Definition{
		ID:          appid.NewID(),
		TenantID:    idn.TenantID,
		WorkspaceID: in.WorkspaceID,
		Key:         in.Key,
		Name:        in.Name,
		Description: in.Description,
		Enabled:     in.Enabled,
		Trigger:     in.Trigger,
		Conditions:  in.Conditions,
		Actions:     in.Actions,
		Policy:      orPolicy(in.Policy),
		CreatedBy:   idn.ID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.repo.CreateDefinition(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}

func orPolicy(p *dautomation.ExecutionPolicy) dautomation.ExecutionPolicy {
	if p == nil {
		return dautomation.ExecutionPolicy{StopOnActionError: false}
	}
	return *p
}

// validateConditions checks the condition tree, enforcing a maximum nesting
// depth (PRD 29.4 unbounded recursive structures).
func validateConditions(conds []dautomation.Condition, depth int) error {
	if depth > 5 {
		return apperrors.ConfigurationInvalid("conditions exceed maximum nesting depth of 5")
	}
	for _, c := range conds {
		switch c.Type {
		case "and", "or", "not":
			if len(c.Children) == 0 {
				return apperrors.Validation("group condition %q requires children", c.Type)
			}
			if err := validateConditions(c.Children, depth+1); err != nil {
				return err
			}
		case "field", "tag_present", "assignee_is", "state_in":
			if c.Type == "field" && c.Field == "" {
				return apperrors.Validation("field condition requires a field name")
			}
		default:
			return apperrors.Validation("unknown condition type %q", c.Type)
		}
	}
	return nil
}

// HandleEvent evaluates all enabled automations of the tenant against a
// domain event (PRD 22). Loop protection: events emitted by an automation
// carry "_automation" in the payload and that automation will not re-trigger
// itself; rate limiting guards runaway loops.
func (s *Service) HandleEvent(ctx context.Context, evt devent.Event) error {
	defs, err := s.repo.ListEnabled(ctx, evt.TenantID)
	if err != nil {
		return err
	}
	payload := map[string]any{}
	_ = json.Unmarshal(evt.Payload, &payload)

	for _, def := range defs {
		if !triggerMatches(string(def.Trigger.Type), evt.Type) {
			continue
		}
		// Loop protection: skip when this automation produced the event.
		if src, ok := payload["_automation"].(string); ok && src == def.Key {
			continue
		}
		// Rate limit (PRD 22.5).
		if def.Policy.MaxRunsPerHour > 0 {
			n, err := s.repo.CountRunsSince(ctx, def.ID, time.Now().Add(-time.Hour))
			if err != nil {
				return err
			}
			if n >= def.Policy.MaxRunsPerHour {
				continue
			}
		}
		if !conditionsMatch(def.Conditions, payload, evt) {
			continue
		}
		run := &dautomation.Run{
			ID:           appid.NewID(),
			TenantID:     evt.TenantID,
			AutomationID: def.ID,
			TriggerEvent: evt.Type,
			Status:       "running",
			StartedAt:    time.Now().UTC(),
		}
		if err := s.repo.CreateRun(ctx, run); err != nil {
			return err
		}
		failed := ""
		for _, action := range def.Actions {
			if err := s.executor.Execute(ctx, &def, action, evt); err != nil {
				failed = err.Error()
				if def.Policy.StopOnActionError {
					break
				}
				continue
			}
			run.ActionsRun++
		}
		now := time.Now().UTC()
		if failed != "" {
			run.Status = "failed"
			run.Error = failed
		} else {
			run.Status = "completed"
		}
		run.FinishedAt = &now
		if err := s.repo.FinishRun(ctx, run); err != nil {
			return err
		}
	}
	return nil
}

// triggerMatches maps automation triggers onto domain event types (PRD 22.2).
func triggerMatches(trigger, eventType string) bool {
	switch trigger {
	case "task_assigned":
		return eventType == devent.TypeTaskAssigned
	case "workflow_transition":
		return eventType == devent.TypeTaskTransitioned
	case "entity_created":
		return eventType == devent.TypeEntityCreated || eventType == devent.TypeTaskCreated
	case "entity_updated":
		return eventType == devent.TypeEntityUpdated || eventType == devent.TypeTaskUpdated
	case "entity_archived":
		return eventType == devent.TypeTaskArchived || eventType == devent.TypeEntityArchived
	case "agent_execution_started":
		return eventType == devent.TypeAgentExecStarted
	case "agent_execution_completed":
		return eventType == devent.TypeAgentExecCompleted
	case "agent_execution_failed":
		return eventType == devent.TypeAgentExecFailed
	default:
		return false
	}
}

// conditionsMatch evaluates the declarative condition tree against the
// event payload (PRD 22.3).
func conditionsMatch(conds []dautomation.Condition, payload map[string]any, evt devent.Event) bool {
	if len(conds) == 0 {
		return true
	}
	for _, c := range conds {
		if !evalCondition(c, payload, evt) {
			return false
		}
	}
	return true
}

func evalCondition(c dautomation.Condition, payload map[string]any, evt devent.Event) bool {
	switch c.Type {
	case "and":
		for _, ch := range c.Children {
			if !evalCondition(ch, payload, evt) {
				return false
			}
		}
		return true
	case "or":
		for _, ch := range c.Children {
			if evalCondition(ch, payload, evt) {
				return true
			}
		}
		return false
	case "not":
		for _, ch := range c.Children {
			if evalCondition(ch, payload, evt) {
				return false
			}
		}
		return true
	case "field":
		got := lookupPath(payload, c.Field)
		return compareValues(got, c.Op, c.Value)
	case "tag_present":
		var tag string
		_ = json.Unmarshal(c.Value, &tag)
		tags, _ := payload["tags"].([]any)
		for _, t := range tags {
			if s, ok := t.(string); ok && s == tag {
				return true
			}
		}
		return false
	case "assignee_is":
		var who string
		_ = json.Unmarshal(c.Value, &who)
		ids, _ := payload["assignee_ids"].([]any)
		for _, t := range ids {
			if s, ok := t.(string); ok && s == who {
				return true
			}
		}
		return false
	case "state_in":
		var states []string
		_ = json.Unmarshal(c.Value, &states)
		state, _ := payload["state_key"].(string)
		for _, s := range states {
			if s == state {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// lookupPath resolves dot-paths into nested payload maps.
func lookupPath(payload map[string]any, path string) any {
	cur := any(payload)
	for _, part := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[part]
	}
	return cur
}

func compareValues(got any, op dautomation.ConditionOp, wantRaw json.RawMessage) bool {
	var want any
	_ = json.Unmarshal(wantRaw, &want)
	switch op {
	case dautomation.OpEquals:
		return fmtEq(got, want)
	case dautomation.OpNotEquals:
		return !fmtEq(got, want)
	case dautomation.OpEmpty:
		return got == nil || got == ""
	case dautomation.OpNotEmpty:
		return !(got == nil || got == "")
	default:
		// greater_than / less_than / contains / in for numeric and string.
		gf, gok := got.(float64)
		wf, wok := want.(float64)
		if gok && wok {
			switch op {
			case dautomation.OpGreaterThan:
				return gf > wf
			case dautomation.OpLessThan:
				return gf < wf
			}
		}
		gs, _ := got.(string)
		ws, _ := want.(string)
		switch op {
		case dautomation.OpContains:
			return strings.Contains(gs, ws)
		case dautomation.OpIn:
			var list []string
			_ = json.Unmarshal(wantRaw, &list)
			for _, v := range list {
				if v == gs {
					return true
				}
			}
			return false
		}
		return false
	}
}

func fmtEq(got, want any) bool {
	gs, gok := got.(string)
	ws, wok := want.(string)
	if gok && wok {
		return gs == ws
	}
	gb, gbok := got.(bool)
	wb, wbok := want.(bool)
	if gbok && wbok {
		return gb == wb
	}
	gf, gfok := got.(float64)
	wf, wfok := want.(float64)
	if gfok && wfok {
		return gf == wf
	}
	gj, _ := json.Marshal(got)
	wj, _ := json.Marshal(want)
	return string(gj) == string(wj)
}

// Administrative listing.

func (s *Service) Get(ctx context.Context, tenantID, automationID string) (*dautomation.Definition, error) {
	return s.repo.GetDefinition(ctx, tenantID, automationID)
}

func (s *Service) List(ctx context.Context, tenantID string, page pagination.PageRequest) (pagination.Page[dautomation.Definition], error) {
	items, total, err := s.repo.ListDefinitions(ctx, tenantID, page.Normalize())
	if err != nil {
		return pagination.Page[dautomation.Definition]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

func (s *Service) Update(ctx context.Context, tenantID, automationID string, in CreateInput) (*dautomation.Definition, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	a, err := s.repo.GetDefinition(ctx, tenantID, automationID)
	if err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	a.Name = in.Name
	a.Description = in.Description
	a.Enabled = in.Enabled
	a.Trigger = in.Trigger
	a.Conditions = in.Conditions
	a.Actions = in.Actions
	if in.Policy != nil {
		a.Policy = *in.Policy
	}
	a.UpdatedAt = time.Now().UTC()
	if err := s.repo.UpdateDefinition(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}

func (s *Service) Delete(ctx context.Context, tenantID, automationID string) error {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return err
	}
	return s.repo.DeleteDefinition(ctx, tenantID, automationID)
}

func (s *Service) ListRuns(ctx context.Context, tenantID, automationID string, page pagination.PageRequest) (pagination.Page[dautomation.Run], error) {
	items, total, err := s.repo.ListRuns(ctx, tenantID, automationID, page.Normalize())
	if err != nil {
		return pagination.Page[dautomation.Run]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}
